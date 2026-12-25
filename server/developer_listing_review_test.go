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
	exec("INSERT INTO staff(account_id,role) VALUES($1,'reviewer')", reviewer)
	game, digest := "listing-fixture", strings.Repeat("a", 128)
	icon := strings.Repeat("b", 128) + ".png"
	exec(`INSERT INTO developer_projects(game,owner_id,title,title_en,description_en,assets,services_revision)
	 VALUES($1,$2,'','A game','Before review',jsonb_build_object('icon',$3::text),5)`, game, owner, icon)
	call := func(uid int64, in request, want error) result {
		t.Helper()
		var out result
		act := developerProject
		switch in.Action {
		case "queue", "approveListing", "publish", "publishListing", "changes":
			act = adminAction
		}
		if err := act(ctx, tx, uid, in, &out); !errors.Is(err, want) {
			t.Fatalf("%s: got %v, want %v", in.Action, err, want)
		}
		return out
	}
	hasChanges := func(game string, want bool) {
		t.Helper()
		details := call(owner, request{Action: "get", Game: game}, nil)
		var detail struct {
			ListingHasChanges bool `json:"listing_has_changes"`
		}
		if err := json.Unmarshal(details.Developer, &detail); err != nil || detail.ListingHasChanges != want {
			t.Fatalf("listing_has_changes = %t, want %t (%v): %s", detail.ListingHasChanges, want, err, details.Developer)
		}
	}
	// Onboarding only seeds the bundled title. The Store's editorial art and
	// translated descriptions are not private uploads or new developer edits.
	const adventure = "arduventure"
	exec(`INSERT INTO developer_projects(game,owner_id,title,genre)
	 VALUES($1,$2,'Arduventure','rpg')`, adventure, owner)
	checkCover := func(want string, removed bool) {
		t.Helper()
		var state struct {
			Changes []string `json:"listing_changes"`
			Removed bool     `json:"cover_removed"`
			Version int      `json:"legacy_version"`
		}
		raw := call(owner, request{Action: "get", Game: adventure}, nil).Developer
		if err := json.Unmarshal(raw, &state); err != nil || strings.Join(state.Changes, ",") != want ||
			state.Removed != removed || state.Version != 0x010001 {
			t.Fatalf("unexpected cover state: %s (%v)", raw, err)
		}
		hasChanges(adventure, want != "")
	}
	checkCover("", false)
	call(owner, request{Action: "submitListing", Game: adventure}, errConflict)
	call(owner, request{Action: "removeAsset", Game: adventure, Code: "cover"}, nil)
	checkCover("cover", true)
	call(owner, request{Action: "submitListing", Game: adventure, Cursor: 1}, nil)
	var kept bool
	if err := tx.QueryRowContext(ctx, `SELECT description=$2::jsonb->>'uk' AND description_en=$2::jsonb->>'en'
	   AND 'cover'=ANY(removed_assets) FROM developer_submissions WHERE project=$1`,
		adventure, legacyListingBaseline(adventure)).Scan(&kept); err != nil || !kept {
		t.Fatalf("cover-only submission lost the inherited listing: %v", err)
	}
	exec(`UPDATE developer_submissions SET status='published' WHERE project=$1`, adventure)
	checkCover("", true)
	exec(`UPDATE developer_projects SET assets='{"cover":"new.png"}' WHERE game=$1`, adventure)
	checkCover("cover", false)
	// Historical stale removal markers cannot override a re-upload.
	exec(`UPDATE developer_submissions SET assets='{"cover":"new.png"}',removed_assets='{}' WHERE project=$1`, adventure)
	checkCover("", false)
	exec(`UPDATE developer_projects SET description_en='New copy' WHERE game=$1`, adventure)
	checkCover("description", false)

	legacy := "ardubreakout"
	exec(`INSERT INTO developer_projects(game,owner_id,title,description,title_en,description_en,genre)
	 SELECT $1,$2,data->>'name',data->>'uk',data->>'name',data->>'en',data->>'genre' FROM (SELECT $3::jsonb AS data) original`,
		legacy, owner, legacyListingBaseline(legacy))
	hasChanges(legacy, false)
	call(owner, request{Action: "submitListing", Game: legacy}, errConflict)
	// The bundled gallery keeps its original order, even with holes in the
	// private slot names. Only real reorders/replacements need a review.
	exec(`UPDATE developer_projects SET assets=jsonb_build_object(
	    'screen1',$2::jsonb->'screenshots'->0,'screen4',$2::jsonb->'screenshots'->1) WHERE game=$1`,
		legacy, legacyListingBaseline(legacy))
	hasChanges(legacy, false)
	call(owner, request{Action: "submitListing", Game: legacy}, errConflict)
	call(owner, request{Action: "swapScreens", Game: legacy, Code: "screen1", Text: "screen4"}, nil)
	hasChanges(legacy, true)
	call(owner, request{Action: "swapScreens", Game: legacy, Code: "screen1", Text: "screen4"}, nil)
	hasChanges(legacy, false)
	call(owner, request{Action: "removeAsset", Game: legacy, Code: "cover"}, nil)
	hasChanges(legacy, true)
	discard := request{Action: "discardCover", Game: legacy, Cursor: 3}
	call(other, discard, errConflict)
	call(owner, request{Action: "discardCover", Game: legacy, Cursor: 2}, errConflict)
	hasChanges(legacy, true)
	call(owner, discard, nil)
	hasChanges(legacy, false)
	call(owner, discard, errConflict)
	var preserved bool
	if err := tx.QueryRowContext(ctx, `SELECT assets ? 'screen4' AND assets ? 'screen1' AND NOT (assets ? 'cover')
	  AND listing_removed_assets='{}' AND services_revision=4 FROM developer_projects WHERE game=$1`, legacy).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("discard did not preserve the gallery and inherited cover: %v", err)
	}
	exec(`UPDATE developer_projects SET assets=jsonb_build_object('icon',$2::text) WHERE game=$1`, legacy, icon)
	hasChanges(legacy, true)
	exec(`UPDATE developer_projects SET assets='{}' WHERE game=$1`, legacy)
	hasChanges(legacy, false)
	call(owner, request{Action: "removeAsset", Game: legacy, Code: "icon"}, nil)
	hasChanges(legacy, true)
	var removed struct {
		IconRemoved bool `json:"icon_removed"`
	}
	if err := json.Unmarshal(call(owner, request{Action: "get", Game: legacy}, nil).Developer, &removed); err != nil || !removed.IconRemoved {
		t.Fatalf("removed published icon should not return in the draft: %+v (%v)", removed, err)
	}
	hasChanges(game, false)
	submit := request{Action: "submitListing", Game: game, Cursor: 5}
	call(owner, submit, errConflict) // A first release still needs a binary.
	exec(`INSERT INTO developer_builds(project,sha512,version,bytes,architectures) VALUES($1,$2,256,99,'ESP32')`, game, digest)
	exec(`INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets,status,genre)
	 VALUES($1,$2,'','','A game','Before review',jsonb_build_object('icon',$3::text),'published',NULL)`, game, digest, icon)
	hasChanges(game, false)
	call(owner, submit, errConflict)
	// Store mirrors the available translation. Materializing it isn't an edit.
	exec(`UPDATE developer_projects SET title=title_en,description=description_en WHERE game=$1`, game)
	hasChanges(game, false)
	call(owner, submit, errConflict)
	exec(`UPDATE developer_projects SET title='',description='',services_revision=6 WHERE game=$1`, game)
	hasChanges(game, false)
	submit.Cursor = 6
	call(owner, submit, errConflict)
	exec(`UPDATE developer_projects SET assets='{}' WHERE game=$1`, game)
	hasChanges(game, true)
	exec(`UPDATE developer_projects SET assets=jsonb_build_object('icon',$2::text) WHERE game=$1`, game, icon)
	hasChanges(game, false)
	exec(`UPDATE developer_submissions SET description_en='Earlier release' WHERE project=$1`, game)
	hasChanges(game, true)
	call(owner, submit, errConflict) // A changed listing must have a category.
	exec(`UPDATE developer_submissions SET description_en='Before review' WHERE project=$1`, game)
	exec(`UPDATE developer_projects SET genre='puzzle' WHERE game=$1`, game)
	hasChanges(game, true) // A category-only edit is sufficient.
	call(other, submit, errConflict)
	call(owner, request{Action: "submitListing", Game: game, Cursor: 4}, errConflict)
	call(owner, submit, nil)
	exec(`UPDATE developer_projects SET assets='{}',description_en='Later draft',genre='rpg',services_revision=7 WHERE game=$1`, game)
	out := call(reviewer, request{Action: "queue"}, nil)
	var queue []struct {
		ID          int64
		SHA         *string `json:"sha512"`
		ListingOnly bool    `json:"listing_only"`
		Description string  `json:"description_en"`
		Assets      map[string]string
		Genre       string
	}
	if err := json.Unmarshal(out.Admin, &queue); err != nil ||
		len(queue) != 1 || queue[0].SHA != nil || !queue[0].ListingOnly ||
		queue[0].Description != "Before review" || queue[0].Assets["icon"] != icon || queue[0].Genre != "puzzle" {
		t.Fatalf("expected a frozen, build-free review: %s (%v)", out.Admin, err)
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
	if err := markFixturePublication(ctx, tx, catalogGame{ID: game, ListingReviewID: id}); err != nil {
		t.Fatal(err)
	}
	call(other, request{Action: "publishListing", Job: id}, errDenied)
	dispatched := call(reviewer, request{Action: "publishListing", Job: id}, nil)
	if dispatched.storeDispatchAt.IsZero() {
		t.Fatal("Listing dispatch omitted committed generation")
	}
	var snapshot map[string]any
	if err := json.Unmarshal(dispatched.Admin, &snapshot); err != nil ||
		snapshot["kind"] != "listing" || snapshot["description_en"] != "Before review" || snapshot["genre"] != "puzzle" || snapshot["sha512"] != nil {
		t.Fatalf("dispatch should contain the frozen listing and no build: %s (%v)", dispatched.Admin, err)
	}
	call(reviewer, request{Action: "publishListing", Job: id}, errConflict)
	exec("UPDATE developer_submissions SET workflow_failed=true,workflow_run=42 WHERE id=$1", id)
	retry := call(reviewer, request{Action: "publishListing", Job: id}, nil)
	if string(retry.Admin) != string(dispatched.Admin) {
		t.Fatalf("retry must send the same reviewed snapshot: %s vs %s", retry.Admin, dispatched.Admin)
	}
	exec("UPDATE developer_submissions SET workflow_run=43 WHERE id=$1", id)
	if err := markFixturePublication(ctx, tx, catalogGame{ID: "wrong-game", ListingReviewID: id}); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT status FROM developer_submissions WHERE id=$1`, id).Scan(&status); err != nil || status != "approved" {
		t.Fatalf("wrong catalog entry must not publish the listing: %q, %v", status, err)
	}
	if err := markFixturePublication(ctx, tx, catalogGame{ID: game, ListingReviewID: id}); err != nil {
		t.Fatal(err)
	}
	if out := call(reviewer, request{Action: "queue"}, nil); string(out.Admin) != "[]" {
		t.Fatalf("published listing should move out of queue: %s", out.Admin)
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
	hasChanges(game, true)
	exec(`UPDATE developer_projects SET description_en='Before review',genre='puzzle',assets=jsonb_build_object('icon',$2::text) WHERE game=$1`, game, icon)
	hasChanges(game, false)
	call(owner, request{Action: "submitListing", Game: game, Cursor: 7}, errConflict)
	exec(`UPDATE developer_projects SET description_en='Later draft',assets='{}' WHERE game=$1`, game)
	hasChanges(game, true)
	call(owner, request{Action: "submitListing", Game: game, Cursor: 7}, nil)

	// Discarding a private replacement must restore the reviewed filename, not
	// remove it. Later text-only submissions inherit the last actual gallery.
	const covers = "listing-cover"
	exec(`INSERT INTO developer_projects(game,owner_id,title,title_en,genre,assets,listing_removed_assets)
	  VALUES($1,$2,'','Cover','arcade','{"cover":"new.png","screen1":"one","screen3":"two"}','{icon}')`, covers, owner)
	exec(`INSERT INTO developer_builds(project,sha512,version,bytes,architectures) VALUES($1,$2,256,99,'ESP32')`, covers, digest)
	exec(`INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets,status,genre)
	  VALUES ($1,$2,'','','Cover','','{"cover":"old.png","screen1":"one","screen2":"two"}','published','arcade')`, covers, digest)
	exec(`INSERT INTO developer_submissions(project,listing_only,title,description,title_en,description_en,assets,status,genre,removed_assets)
	  VALUES ($1,true,'','','Cover','','{"cover":"old.png"}','published','arcade','{icon}')`, covers)
	hasChanges(covers, true)
	call(owner, request{Action: "discardCover", Game: covers}, nil)
	hasChanges(covers, false)
	if err := tx.QueryRowContext(ctx, `SELECT assets->>'cover'='old.png' AND assets->>'screen3'='two'
	  AND listing_removed_assets='{icon}' FROM developer_projects WHERE game=$1`, covers).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("discard failed to restore only the original cover: %v", err)
	}
	exec(`UPDATE developer_projects SET assets=assets-'screen1'-'screen3' WHERE game=$1`, covers)
	hasChanges(covers, false)
	exec(`UPDATE developer_projects SET assets=assets||'{"screen1":"one","screen2":"replaced"}' WHERE game=$1`, covers)
	hasChanges(covers, true)
	first := "first-release-genre"
	exec(`INSERT INTO developer_projects(game,owner_id,title_en,title,assets)
	 VALUES($1,$2,'First','','{"screen1":"one","screen2":"two"}')`, first, owner)
	exec(`INSERT INTO developer_releases(project,version,source_digest,source_bytes,sdk,declarations) VALUES($1,256,$2,99,'0.2.1','[]')`, first, digest)
	exec(`INSERT INTO developer_builds(project,sha512,version,bytes,architectures,source_digest,target) VALUES($1,$2,256,99,'ESP32',$3,'esp32')`, first, strings.Repeat("e", 128), digest)
	buildReview := request{Action: "submit", Game: first, Code: digest}
	call(owner, buildReview, currentGameSDKRequired)
	exec(`UPDATE developer_builds SET compatibility=jsonb_build_object('sdk_version',$2::text) WHERE project=$1`, first, currentGameSDK)
	call(owner, buildReview, errConflict)
	exec("UPDATE developer_projects SET genre='strategy' WHERE game=$1", first)
	call(owner, buildReview, nil)
	var buildID int64
	if err := tx.QueryRowContext(ctx, "SELECT id FROM developer_submissions WHERE project=$1", first).Scan(&buildID); err != nil {
		t.Fatal(err)
	}
	build := call(reviewer, request{Action: "publish", Job: buildID}, nil)
	if err := json.Unmarshal(build.Admin, &snapshot); err != nil || snapshot["genre"] != "strategy" || snapshot["source_digest"] != digest {
		t.Fatalf("full build dispatch should contain the frozen category and build: %s (%v)", build.Admin, err)
	}
}
