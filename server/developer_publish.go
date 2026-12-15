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
	return os.Getenv("DEVELOPER_STORE_TOKEN") != ""
}

func storeWorkflow() githubBuilds {
	return githubBuilds{api: developerDispatchPath, token: os.Getenv("DEVELOPER_STORE_TOKEN"),
		client: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}}
}

func dispatchStore(ctx context.Context, release json.RawMessage) (int64, error) {
	// A nested JSON string is passed as workflow data, never as shell source.
	body, err := json.Marshal(map[string]any{
		"ref": "main", "inputs": map[string]string{"release": string(release)},
	})
	if err != nil {
		return 0, err
	}
	store := storeWorkflow()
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

func reconcileDeveloperReleases(db *sql.DB) {
	client := http.Client{Timeout: 15 * time.Second}
	root, _ := hex.DecodeString(storeRoot)
	get := func(ctx context.Context, path string, limit int64) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, storeSite+path, nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("Store catalog: HTTP %d", resp.StatusCode)
		}
		return io.ReadAll(io.LimitReader(resp.Body, limit))
	}
	sync := func(ctx context.Context) error {
		var pending bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM developer_submissions WHERE status='approved' AND (NOT listing_only OR dispatch_at IS NOT NULL))`).Scan(&pending); err != nil || !pending {
			return err
		}
		data, err := get(ctx, "catalog.json", 512<<10)
		if err != nil {
			return err
		}
		sig, err := get(ctx, "catalog.json.sig", 201)
		if err != nil {
			return err
		}
		var catalog struct {
			Games []struct {
				ID              string
				BuildHash       string `json:"build_sha512"`
				ReviewID        int64  `json:"review_id"`
				ListingReviewID int64  `json:"listing_review_id"`
			}
		}
		if !verifyCatalog(ed25519.PublicKey(root), data, sig) || json.Unmarshal(data, &catalog) != nil {
			return invalidModule
		}
		for _, game := range catalog.Games {
			if err := markCatalogPublication(ctx, db, game.ID, game.BuildHash, game.ReviewID, game.ListingReviewID); err != nil {
				return err
			}
		}
		return nil
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		if err := sync(ctx); err != nil {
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
		 WHERE status='approved' AND NOT listing_only AND id=$1 AND project=$2 AND sha512=$3`, buildReview, game, digest); err != nil {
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
