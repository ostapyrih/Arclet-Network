package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
)

// Other DB suites exercise this operation after an artificial workflow run finishes.
func markFixturePublication(ctx context.Context, db interface {
	dispatchQueryer
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, g catalogGame) error {
	dispatches, err := pendingCatalogDispatches(ctx, db)
	if err != nil {
		return err
	}
	return markSignedPublication(ctx, db, g, dispatches)
}
func TestSignedCatalogReconcilesOnlyExactApprovedDispatch(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_CATALOG") != "1" {
		t.Skip("requires temporary loopback PostgreSQL")
	}
	db := isolatedLoopbackBuildDB(t)
	ctx := context.Background()
	var owner, reviewer, review int64
	for nick, dest := range map[string]*int64{"CatalogOwner": &owner, "CatalogReviewer": &reviewer} {
		if err := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", nick).Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO developer_reviewers(account_id) VALUES($1)", reviewer)
	exec("INSERT INTO developer_projects(game,owner_id,title) VALUES($1,$2,'Big Native Game')", nativeFixtureID, owner)
	exec("INSERT INTO developer_builds(project,sha512,version,bytes,architectures) VALUES($1,$2,520,$3,'ESP32-S3')", nativeFixtureID, nativeFixtureSource, nativeFixtureBytes)
	if err := db.QueryRow(`INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets,
 status,reviewer_id,dispatch_at,workflow_run) VALUES($1,$2,'Big Native Game','','','','{}','approved',$3,now(),123)
 RETURNING id`, nativeFixtureID, nativeFixtureSource, reviewer).Scan(&review); err != nil {
		t.Fatal(err)
	}
	fixture := newSignedCatalogFixture(t, review, 0)
	detail := "v1/" + nativeFixtureRevision + "/games/" + nativeFixtureID + ".json"
	status := func(id int64, want string) {
		t.Helper()
		var value string
		if err := db.QueryRow("SELECT status FROM developer_submissions WHERE id=$1", id).Scan(&value); err != nil || value != want {
			t.Fatalf("status %d got %q want %q (%v)", id, value, want, err)
		}
	}
	reconcile := func(f signedCatalogFixture) {
		t.Helper()
		if err := syncDeveloperReleases(ctx, db, f.root, f.get); err != nil {
			t.Fatal(err)
		}
	}
	// Signature or revision mismatch must never mutate review state.
	corrupt := func(ctx context.Context, p string, limit int) ([]byte, error) {
		if !strings.HasPrefix(p, "v1/") {
			t.Error("unexpected alternate catalog")
		}
		if p == detail+".sig" {
			return make([]byte, 200), nil
		}
		return fixture.get(ctx, p, limit)
	}
	if err := syncDeveloperReleases(ctx, db, fixture.root, corrupt); err == nil {
		t.Fatal("corrupt detail accepted")
	}
	status(review, "approved")
	// The served archive hash is not the uploaded source hash. A catalog
	// correctly signed with the wrong source must not mark this review.
	raw := fixture.objects[detail]
	fixture.objects[detail] = []byte(strings.Replace(string(raw), nativeFixtureSource, nativeFixtureServed, 1))
	reconcile(fixture)
	status(review, "approved")
	fixture.objects[detail] = raw
	exec("UPDATE developer_builds SET version=521 WHERE project=$1", nativeFixtureID)
	reconcile(fixture)
	status(review, "approved")
	exec("UPDATE developer_builds SET version=520 WHERE project=$1", nativeFixtureID)
	exec("UPDATE developer_submissions SET workflow_failed=true WHERE id=$1", review)
	reconcile(fixture)
	status(review, "approved")
	exec("UPDATE developer_submissions SET workflow_failed=false,workflow_run=NULL WHERE id=$1", review)
	reconcile(fixture)
	status(review, "approved")
	exec("UPDATE developer_submissions SET workflow_run=123 WHERE id=$1", review)
	// The bytes can be valid while the approved dispatch changes during the read.
	var raced atomic.Bool
	if err := syncDeveloperReleases(ctx, db, fixture.root, func(ctx context.Context, p string, limit int) ([]byte, error) {
		if p == signedCatalogIndexPath && raced.CompareAndSwap(false, true) {
			exec("UPDATE developer_submissions SET workflow_run=125, dispatch_at=dispatch_at+interval '1 second' WHERE id=$1", review)
		}
		return fixture.get(ctx, p, limit)
	}); err != nil {
		t.Fatal(err)
	}
	status(review, "approved")
	// An archive snapshot additionally binds source and final byte counts.
	exec("UPDATE developer_submissions SET archive_source_bytes=$2,archive_final_bytes=$2 WHERE id=$1", review, nativeFixtureBytes-128)
	reconcile(fixture)
	status(review, "approved")
	exec("UPDATE developer_submissions SET archive_source_bytes=$2,archive_final_bytes=$2 WHERE id=$1", review, nativeFixtureBytes)
	reconcile(fixture)
	status(review, "published")
	// The database must keep full size metadata, even on a narrower device.
	exec("UPDATE developer_builds SET bytes=$2 WHERE project=$1", nativeFixtureID, arcPackageMaxBytes)
	exec("UPDATE developer_submissions SET archive_source_bytes=$2::bigint-128,archive_final_bytes=$2 WHERE id=$1", review, arcPackageMaxBytes)
	for _, q := range []string{"UPDATE developer_builds SET bytes=4294967296", "UPDATE developer_submissions SET archive_source_bytes=4294967296,archive_final_bytes=4294967296"} {
		if _, err := db.Exec(q); err == nil {
			t.Fatal("database accepted package size outside ARC format")
		}
	}
	var listing int64
	if err := db.QueryRow(`INSERT INTO developer_submissions(project,listing_only,title,description,title_en,description_en,assets,
 status,reviewer_id,dispatch_at,workflow_run) VALUES($1,true,'Big Native Game','','','','{}','approved',$2,now(),124)
 RETURNING id`, nativeFixtureID, reviewer).Scan(&listing); err != nil {
		t.Fatal(err)
	}
	reconcile(newSignedCatalogFixture(t, review, listing))
	status(listing, "published")
	t.Log("verified catalog marks only matched live build and listing approvals; bad signatures, source hash, version and dispatch do not mutate")
}

func TestSignedCatalogBrowsingThroughStore(t *testing.T) {
	chromium := os.Getenv("CHROMIUM")
	if chromium == "" || os.Getenv("ARCLET_CATALOG_BROWSER") != "1" {
		t.Skip("requires compiled web bundle and Chromium")
	}
	fixture := newSignedCatalogFixture(t, 0, 0)
	other := newSignedCatalogFixture(t, 0, 0)
	otherRevision := strings.Repeat("d", 64)
	for key, body := range fixture.objects {
		other.objects[strings.ReplaceAll(key, nativeFixtureRevision, otherRevision)] = []byte(strings.ReplaceAll(string(body), nativeFixtureRevision, otherRevision))
	}
	other.root, other.cert, other.publisher = fixture.root, fixture.cert, fixture.publisher
	var badIndex, badDetail, second atomic.Bool
	// Enqueue uses real cookie auth, PostgreSQL and the same verified reader as the browsing proxy.
	db := isolatedLoopbackBuildDB(t)
	var uid, console int64
	cookie, device := secret(32), digest(secret(32))
	if err := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES('FixtureUser','','','') RETURNING id").Scan(&uid); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("INSERT INTO consoles(device,owner_id,placement_v1) VALUES($1,$2,true) RETURNING number", device, uid).Scan(&console); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '1 hour')", digest(cookie), uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO profile_links(account_id,device,slot) VALUES($1,$2,0)", uid, device); err != nil {
		t.Fatal(err)
	}
	reader := signedCatalogReader{root: fixture.root, get: func(ctx context.Context, key string, limit int) ([]byte, error) {
		if (badIndex.Load() && key == signedCatalogIndexPath+".sig") ||
			(badDetail.Load() && strings.Contains(key, "/games/") && strings.HasSuffix(key, ".sig")) {
			return make([]byte, 200), nil
		}
		if second.Load() {
			return other.get(ctx, key, limit)
		}
		return fixture.get(ctx, key, limit)
	}}
	mux := http.NewServeMux()
	mux.Handle("GET "+signedCatalogRoute+"{document...}", signedCatalogHTTP(reader))
	mux.HandleFunc("GET /store/", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: cookie, Path: "/", HttpOnly: true, Secure: true})
		http.ServeFile(w, r, "../web/index.html")
	})
	mux.Handle("GET /id/", http.StripPrefix("/id/", http.FileServer(http.Dir("../web/dist"))))
	mux.HandleFunc("POST /api/v1/id/me", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"nick":"FixtureUser"}`) })
	mux.HandleFunc("POST /api/v1/id/devices", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"devices":[{"number":%d,"name":"Fixture Console","owner":true,"online":true,"firmware":"0.2.7","canPlace":true,"gameStorage":{"policy":"ask","revision":1},"games":{},"queue":[],"storage":{"sd":{"state":"mounted","total":1073741824,"free":1073741824}}}]}`, console)
	})
	mux.Handle("POST /api/v1/id/{op}", identityWithCatalog(db, nil, dispatchStore, activeNativeBuildStorage(), reader.admitInstall))
	mux.HandleFunc("POST /test/change", func(w http.ResponseWriter, r *http.Request) {
		second.Store(r.URL.Query().Get("edition") == "second")
		badIndex.Store(r.URL.Query().Get("index") == "bad")
		badDetail.Store(r.URL.Query().Get("detail") == "bad")
		w.WriteHeader(204)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	browser := exec.Command("python3", "../tests/store_signed_browser.py")
	browser.Env = append(os.Environ(), "ARCLET_TEST_CATALOG_URL="+srv.URL)
	if b, err := browser.CombinedOutput(); err != nil {
		t.Fatalf("real Store page fixture: %v\n%s", err, b)
	} else {
		t.Log(string(b))
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM commands WHERE device=$1", device).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("expected one healthy install job, got %d", n)
	}
}
