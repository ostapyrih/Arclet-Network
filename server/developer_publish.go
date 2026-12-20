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
	"strconv"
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

func dispatchStore(ctx context.Context, release json.RawMessage, archiveSourceBytes int64) (int64, error) {
	return dispatchStoreWith(ctx, storeWorkflow(), release, archiveSourceBytes)
}

func dispatchStoreWith(ctx context.Context, store githubBuilds, release json.RawMessage, archiveSourceBytes int64) (int64, error) {
	// Keep routing data out of release JSON. This amount is only passed
	// from the committed, reviewed database archive binding, never HTTP input.
	inputs := map[string]string{"release": string(release)}
	if archiveSourceBytes != 0 {
		if archiveSourceBytes <= githubFileLimit || archiveSourceBytes > largeBuildLimit {
			return 0, errArchiveStoreInvalid
		}
		inputs["archived_source_bytes"] = strconv.FormatInt(archiveSourceBytes, 10)
	}
	body, err := json.Marshal(map[string]any{"ref": "main", "inputs": inputs})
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

// The v2 flag selects one verified format for the whole reconciliation.
// Missing/invalid modern data never causes a legacy reconciliation.
func syncDeveloperReleases(ctx context.Context, db *sql.DB, root ed25519.PublicKey, get fetchFile, modern bool) error {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT project FROM developer_submissions
	 WHERE status='approved' AND (NOT listing_only OR dispatch_at IS NOT NULL)`)
	if err != nil {
		return err
	}
	pending := make(map[string]bool)
	for rows.Next() {
		var game string
		if err := rows.Scan(&game); err != nil {
			rows.Close()
			return err
		}
		pending[game] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(pending) == 0 {
		return err
	}
	selectPending := func(g catalogSummary) bool { return pending[g.ID] }
	if modern {
		games, err := (nativeV2Reader{root: root, get: get}).games(ctx, selectPending)
		if err != nil {
			return err
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, game := range games {
			if err := markNativeV2Publication(ctx, tx, game); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	games, err := readStoreGames(ctx, root, get, selectPending)
	if err != nil {
		return err
	}
	for _, game := range games {
		if !pending[game.ID] {
			continue
		}
		if err := markCatalogPublication(ctx, db, game.ID, game.BuildHash, game.ReviewID, game.ListingReviewID); err != nil {
			return err
		}
	}
	return nil
}

func markNativeV2Publication(ctx context.Context, tx *sql.Tx, g catalogGame) error {
	if g.ReviewID > 0 {
		// The catalog binds the original developer hash and the published
		// package separately. Only the exact version and dispatch may close
		// a review. Observing the signed edition does not grant approval.
		var a, b, c int
		_, _ = fmt.Sscanf(g.Version, "%d.%d.%d", &a, &b, &c)
		version := a<<16 | b<<8 | c
		if _, err := tx.ExecContext(ctx, `UPDATE developer_submissions s SET status='published' FROM developer_builds b
 WHERE s.status='approved' AND NOT s.listing_only AND s.id=$1 AND s.project=$2 AND s.sha512=$3
 AND s.dispatch_at IS NOT NULL AND s.workflow_run IS NOT NULL AND NOT s.workflow_failed
 AND b.project=s.project AND b.sha512=s.sha512 AND b.version=$4
 AND (s.archive_source_bytes IS NULL OR (s.archive_source_bytes=b.bytes AND s.archive_final_bytes=$5))`,
			g.ReviewID, g.ID, g.BuildHash, version, g.Size); err != nil {
			return err
		}
	}
	if g.ListingReviewID > 0 {
		_, err := tx.ExecContext(ctx, `UPDATE developer_submissions SET status='published'
 WHERE status='approved' AND listing_only AND dispatch_at IS NOT NULL AND workflow_run IS NOT NULL AND NOT workflow_failed
 AND id=$1 AND project=$2`, g.ListingReviewID, g.ID)
		return err
	}
	return nil
}

func reconcileDeveloperReleases(db *sql.DB) {
	modern := storeNativeV2ReconcileEnabled()
	client := &http.Client{Timeout: 15 * time.Second}
	if modern {
		client = strictStoreCatalogClient()
	}
	root, _ := hex.DecodeString(storeRoot)
	get := func(ctx context.Context, path string, limit int) ([]byte, error) {
		return storeFetch(ctx, client, path, limit)
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		if err := syncDeveloperReleases(ctx, db, root, get, modern); err != nil {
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

// Called only after the catalog signature has been verified.
func markCatalogPublication(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, game, digest string, buildReview, listingReview int64) error {
	if buildReview > 0 && buildHash.MatchString(digest) {
		if _, err := db.ExecContext(ctx, `UPDATE developer_submissions SET status='published'
		 WHERE status='approved' AND NOT listing_only AND id=$1 AND project=$2 AND sha512=$3 AND archive_source_bytes IS NULL`, buildReview, game, digest); err != nil {
			return err
		}
	}
	if listingReview > 0 {
		_, err := db.ExecContext(ctx, `UPDATE developer_submissions SET status='published'
		 WHERE status='approved' AND listing_only AND dispatch_at IS NOT NULL AND id=$1 AND project=$2`, listingReview, game)
		return err
	}
	return nil
}
