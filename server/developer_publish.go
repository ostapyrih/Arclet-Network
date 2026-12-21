package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"
)

var errPublishUnavailable = errors.New("store publishing unavailable")

const developerDispatchPath = "https://api.github.com/repos/ostapyrih/Arclet-Store"

func storePublishingConfigured() bool {
	return os.Getenv("ARCLET_ENV") != testersLabIssuerMode && os.Getenv("DEVELOPER_STORE_TOKEN") != ""
}

func storeWorkflow() githubBuilds {
	return githubBuilds{api: developerDispatchPath, token: os.Getenv("DEVELOPER_STORE_TOKEN"),
		client: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}}
}

func dispatchStore(ctx context.Context, release json.RawMessage) (int64, error) {
	return dispatchStoreWith(ctx, storeWorkflow(), release)
}

func dispatchStoreWith(ctx context.Context, store githubBuilds, release json.RawMessage) (int64, error) {
	body, err := json.Marshal(map[string]any{"ref": "main", "inputs": map[string]string{"release": string(release)}})
	if err != nil {
		return 0, err
	}
	resp, err := store.request(ctx, http.MethodPost, "/actions/workflows/publish.yml/dispatches", "application/vnd.github+json", bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var run struct {
		ID int64 `json:"workflow_run_id"`
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("Store workflow dispatch: HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&run); err != nil || run.ID < 1 {
		return 0, errors.New("Store workflow dispatch did not include a run ID")
	}
	return run.ID, nil
}

// Bind the returned workflow run to the same committed dispatch generation.
// An operator retry or review state change must never let a slow earlier
// GitHub response overwrite a newer approval's run.
func recordStoreWorkflowRun(ctx context.Context, db *sql.DB, review, run int64, generation time.Time) error {
	if review < 1 || run < 1 || generation.IsZero() {
		return errConflict
	}
	recorded, err := db.ExecContext(ctx, `UPDATE developer_submissions SET workflow_run=$2
 WHERE id=$1 AND status='approved' AND dispatch_at=$3 AND NOT workflow_failed AND workflow_run IS NULL`,
		review, run, generation)
	if err != nil {
		return err
	}
	n, err := recorded.RowsAffected()
	if err == nil && n != 1 {
		return errConflict
	}
	return err
}

func checkStoreWorkflow(ctx context.Context, db *sql.DB) error {
	if !storePublishingConfigured() {
		return nil
	}
	rows, err := db.QueryContext(ctx, `SELECT workflow_run FROM developer_submissions
	 WHERE status='approved' AND workflow_run IS NOT NULL AND NOT workflow_failed ORDER BY dispatch_at LIMIT 8`)
	if err != nil {
		return err
	}
	var runs []int64
	for rows.Next() {
		var run int64
		if err := rows.Scan(&run); err != nil {
			rows.Close()
			return err
		}
		runs = append(runs, run)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	store := storeWorkflow()
	for _, run := range runs {
		resp, err := store.request(ctx, http.MethodGet, fmt.Sprintf("/actions/runs/%d", run), "application/vnd.github+json", nil, 0)
		if err != nil {
			return err
		}
		var status struct{ Status, Conclusion string }
		err = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&status)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || err != nil {
			return fmt.Errorf("Store workflow status: HTTP %d", resp.StatusCode)
		}
		if status.Status == "completed" && status.Conclusion != "success" {
			if _, err = db.ExecContext(ctx, `UPDATE developer_submissions SET workflow_failed=true
			 WHERE status='approved' AND workflow_run=$1`, run); err != nil {
				return err
			}
		}
	}
	return nil
}

// Verify the entire selected snapshot before applying any publication changes.
type catalogDispatch struct {
	project string
	at      time.Time
	run     int64
}
type dispatchQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func pendingCatalogDispatches(ctx context.Context, db dispatchQueryer) (map[int64]catalogDispatch, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,project,dispatch_at,workflow_run FROM developer_submissions
     WHERE status='approved' AND dispatch_at IS NOT NULL AND workflow_run IS NOT NULL AND NOT workflow_failed`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pending := make(map[int64]catalogDispatch)
	for rows.Next() {
		var id int64
		var d catalogDispatch
		if err := rows.Scan(&id, &d.project, &d.at, &d.run); err != nil {
			return nil, err
		}
		pending[id] = d
	}
	return pending, rows.Err()
}

func syncDeveloperReleases(ctx context.Context, db *sql.DB, root ed25519.PublicKey, get fetchFile) error {
	dispatches, err := pendingCatalogDispatches(ctx, db)
	if err != nil || len(dispatches) == 0 {
		return err
	}
	pending := make(map[string]bool, len(dispatches))
	for _, d := range dispatches {
		pending[d.project] = true
	}
	selectPending := func(g catalogSummary) bool { return pending[g.ID] }
	games, err := readStoreGames(ctx, root, get, selectPending)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, game := range games {
		if err := markSignedPublication(ctx, tx, game, dispatches); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func markSignedPublication(ctx context.Context, tx interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, g catalogGame, dispatches map[int64]catalogDispatch) error {
	if d, ok := dispatches[g.ReviewID]; ok && d.project == g.ID {
		// The catalog binds the original developer hash and the published
		// package separately. Only the exact version and dispatch may close
		// a review. Observing the signed edition does not grant approval.
		var a, b, c int
		_, _ = fmt.Sscanf(g.Version, "%d.%d.%d", &a, &b, &c)
		version := a<<16 | b<<8 | c
		if _, err := tx.ExecContext(ctx, `UPDATE developer_submissions s SET status='published' FROM developer_builds b
 WHERE s.status='approved' AND NOT s.listing_only AND s.id=$1 AND s.project=$2 AND s.sha512=$3
 AND s.dispatch_at=$6 AND s.workflow_run=$7 AND NOT s.workflow_failed
 AND b.project=s.project AND b.sha512=s.sha512 AND b.version=$4
 AND (s.archive_source_bytes IS NULL OR (s.archive_source_bytes=b.bytes AND s.archive_final_bytes=$5))`,
			g.ReviewID, g.ID, g.BuildHash, version, g.Size, d.at, d.run); err != nil {
			return err
		}
	}
	if d, ok := dispatches[g.ListingReviewID]; ok && d.project == g.ID {
		_, err := tx.ExecContext(ctx, `UPDATE developer_submissions SET status='published'
 WHERE status='approved' AND listing_only AND dispatch_at=$3 AND workflow_run=$4 AND NOT workflow_failed
 AND id=$1 AND project=$2`, g.ListingReviewID, g.ID, d.at, d.run)
		return err
	}
	return nil
}

func reconcileDeveloperReleases(db *sql.DB) {
	client := strictStoreCatalogClient()
	root, _ := hex.DecodeString(storeRoot)
	get := func(ctx context.Context, path string, limit int) ([]byte, error) {
		return storeFetch(ctx, client, path, limit)
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		if err := syncDeveloperReleases(ctx, db, root, get); err != nil {
			log.Print("developer release reconciliation: ", err)
		}
		cancel()
		ctx, cancel = context.WithTimeout(context.Background(), 15*time.Second)
		if err := checkStoreWorkflow(ctx, db); err != nil {
			log.Print("developer workflow reconciliation: ", err)
		}
		cancel()
		<-ticker.C
	}
}
