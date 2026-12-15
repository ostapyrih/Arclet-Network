package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestDeveloperListingReview(t *testing.T) {
	dsn := os.Getenv("ARCLET_LISTING_TEST_DSN")
	if dsn == "" {
		t.Skip("set ARCLET_LISTING_TEST_DSN to a disposable migrated PostgreSQL database")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	account := func(nick string) int64 {
		t.Helper()
		var id int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO accounts(nick,salt,password_hash,recovery_hash)
		 VALUES($1,'','','') RETURNING id`, nick).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	owner, reviewer, other := account("ListingOwner"), account("ListingReviewer"), account("ListingOther")
	exec("INSERT INTO developer_reviewers VALUES($1)", reviewer)
	game, digest := "listing-fixture", strings.Repeat("a", 128)
	icon := strings.Repeat("b", 128) + ".png"
	exec(`INSERT INTO developer_projects(game,owner_id,title,title_en,description_en,assets,services_revision)
	 VALUES($1,$2,'','A game','Before review',jsonb_build_object('icon',$3::text),5)`, game, owner, icon)
	call := func(uid int64, in request, want error) result {
		t.Helper()
		var out result
		if err := developerProject(ctx, tx, uid, in, &out); !errors.Is(err, want) {
			t.Fatalf("%s: got %v, want %v", in.Action, err, want)
		}
		return out
	}
	submit := request{Action: "submitListing", Game: game, Cursor: 5}
	call(owner, submit, errConflict) // A first release still needs a binary.
	exec(`INSERT INTO developer_builds(project,sha512,version,bytes,architectures) VALUES($1,$2,256,99,'ESP32')`, game, digest)
	exec(`INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets,status)
	 VALUES($1,$2,'','','A game','','{}','published')`, game, digest)
	call(other, submit, errConflict)
	call(owner, request{Action: "submitListing", Game: game, Cursor: 4}, errConflict)
	call(owner, submit, nil)
	exec(`UPDATE developer_projects SET assets='{}',description_en='Later draft',services_revision=6 WHERE game=$1`, game)
	out := call(reviewer, request{Action: "queue"}, nil)
	var queue []struct {
		ID          int64
		SHA         *string `json:"sha512"`
		ListingOnly bool    `json:"listing_only"`
		Description string  `json:"description_en"`
		Assets      map[string]string
	}
	if err := json.Unmarshal(out.Developer, &queue); err != nil ||
		len(queue) != 1 || queue[0].SHA != nil || !queue[0].ListingOnly ||
		queue[0].Description != "Before review" || queue[0].Assets["icon"] != icon {
		t.Fatalf("expected a frozen, build-free review: %s (%v)", out.Developer, err)
	}
	id := queue[0].ID
	call(other, request{Action: "approveListing", Job: id}, errDenied)
	t.Setenv("ARCLET_ENV", "production")
	t.Setenv("DEVELOPER_STORE_TOKEN", "test-not-used-for-network")
	call(reviewer, request{Action: "publish", Job: id}, errConflict)
	call(reviewer, request{Action: "approveListing", Job: id}, nil)
	var status string
	var run sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT status,workflow_run FROM developer_submissions WHERE id=$1`, id).Scan(&status, &run); err != nil || status != "approved" || run.Valid {
		t.Fatalf("approval must not start a build publication: %s %v %v", status, run, err)
	}
	if err := markCatalogPublication(ctx, tx, game, "", 0, id); err != nil {
		t.Fatal(err)
	}
	call(other, request{Action: "publishListing", Job: id}, errDenied)
	dispatched := call(reviewer, request{Action: "publishListing", Job: id}, nil)
	var snapshot map[string]any
	if err := json.Unmarshal(dispatched.Developer, &snapshot); err != nil ||
		snapshot["kind"] != "listing" || snapshot["description_en"] != "Before review" || snapshot["sha512"] != nil {
		t.Fatalf("dispatch should contain the frozen listing and no build: %s (%v)", dispatched.Developer, err)
	}
	call(reviewer, request{Action: "publishListing", Job: id}, errConflict)
	exec("UPDATE developer_submissions SET workflow_failed=true,workflow_run=42 WHERE id=$1", id)
	retry := call(reviewer, request{Action: "publishListing", Job: id}, nil)
	if string(retry.Developer) != string(dispatched.Developer) {
		t.Fatalf("retry must send the same reviewed snapshot: %s vs %s", retry.Developer, dispatched.Developer)
	}
	if err := markCatalogPublication(ctx, tx, "wrong-game", digest, 0, id); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT status FROM developer_submissions WHERE id=$1`, id).Scan(&status); err != nil || status != "approved" {
		t.Fatalf("wrong catalog entry must not publish the listing: %q, %v", status, err)
	}
	if err := markCatalogPublication(ctx, tx, game, "", 0, id); err != nil {
		t.Fatal(err)
	}
	if out := call(reviewer, request{Action: "queue"}, nil); string(out.Developer) != "[]" {
		t.Fatalf("published listing should move out of queue: %s", out.Developer)
	}
	if err := tx.QueryRowContext(ctx, `SELECT status FROM developer_submissions WHERE id=$1`, id).Scan(&status); err != nil || status != "published" {
		t.Fatalf("signed listing marker should confirm publication: %q, %v", status, err)
	}
	details := call(owner, request{Action: "get", Game: game}, nil)
	var detail struct {
		ListingReviewAllowed bool `json:"listing_review_allowed"`
		Submissions          []struct {
			ID          int64
			ListingOnly bool `json:"listing_only"`
		}
	}
	if err := json.Unmarshal(details.Developer, &detail); err != nil || !detail.ListingReviewAllowed ||
		len(detail.Submissions) != 2 || detail.Submissions[0].ID != id || !detail.Submissions[0].ListingOnly {
		t.Fatalf("owner should see listing and build in history: %s (%v)", details.Developer, err)
	}
	call(owner, request{Action: "submitListing", Game: game, Cursor: 6}, nil)
}
