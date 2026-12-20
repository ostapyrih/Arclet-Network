//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestApprovedStoreSourceOverHTTPS(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_STORE_SOURCE") != "1" || !largeBuildMappingSupported {
		t.Skip("requires isolated loopback PostgreSQL and Linux read-only archive staging")
	}
	db := isolatedLoopbackBuildDB(t)
	t.Setenv("ARCLET_PRIVATE_LARGE_BUILDS", "1")
	t.Setenv("ARCLET_STORE_LARGE_PUBLISH", "0")
	f := newSourceOIDCFixture(t)
	runID, _ := parseStoreSourceID(sourceFixtureRun)
	cookie := secret(32)
	ctx := context.Background()
	const game = "test-game"
	sqlExec := func(q string, a ...any) {
		t.Helper()
		if _, err := db.Exec(q, a...); err != nil {
			t.Fatal(err)
		}
	}
	var owner, reviewer int64
	for nick, id := range map[string]*int64{"ArchiveOwner": &owner, "ArchiveReviewer": &reviewer} {
		if err := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", nick).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	sqlExec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '1 hour')", digest(cookie), owner)
	sqlExec("INSERT INTO developer_reviewers(account_id) VALUES($1)", reviewer)
	sqlExec(`INSERT INTO developer_projects(game,owner_id,title,genre,assets)
 VALUES($1,$2,'Big resources','puzzle','{"screen1":"one","screen2":"two"}')`, game, owner)

	mux := http.NewServeMux()
	mux.Handle("GET "+storeSourcePath, storeSourceHTTP(db, f.workload))
	builds := developerBuildsWithStore(db, make(chan struct{}, 1), githubBuilds{})
	mux.Handle("POST /api/v1/developer/builds/{game}", builds)
	mux.Handle("GET /api/v1/developer/builds/{game}/{hash}", builds)
	mux.Handle("POST /api/v1/id/{op}", identity(db, nil))
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	call := func(method, path, bearer, ownerCookie, media string, body io.Reader, n int64) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if media != "" {
			req.Header.Set("Content-Type", media)
		}
		if ownerCookie != "" {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: ownerCookie})
		}
		req.ContentLength = n
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	expect := func(resp *http.Response, status int) []byte {
		t.Helper()
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
		if err != nil || resp.StatusCode != status {
			t.Fatalf("got %d want %d: %s (%v)", resp.StatusCode, status, data, err)
		}
		return data
	}
	archive := filepath.Join(t.TempDir(), "game.arc")
	wantHash := largeARCFixture(t, archive, largeBuildLimit)
	src, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	const buildPath = "/api/v1/developer/builds/" + game
	upload := expect(call("POST", buildPath, "", cookie, "application/octet-stream", src, largeBuildLimit), 200)
	if !bytes.Contains(upload, []byte(wantHash)) {
		t.Fatal("upload did not bind expected digest")
	}
	command, _ := json.Marshal(map[string]string{"action": "submit", "game": game, "code": wantHash})
	expect(call("POST", "/api/v1/id/developer", "", cookie, "application/json", bytes.NewReader(command), int64(len(command))), 503)
	// Simulate an approved dispatch in local fixtures only. Production large
	// submit/publish gates deliberately remain exact and closed.
	var review int64
	var first, next time.Time
	err = db.QueryRow(`INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets,
 status,reviewer_id,dispatch_at) VALUES($1,$2,'Big resources','','','','{}','approved',$3,now()-interval '10 seconds')
 RETURNING id,dispatch_at`, game, wantHash, reviewer).Scan(&review, &first)
	if err != nil {
		t.Fatal(err)
	}
	err = db.QueryRow("UPDATE developer_submissions SET dispatch_at=now() WHERE id=$1 RETURNING dispatch_at", review).Scan(&next)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/internal/store-builds/" + strconv.FormatInt(review, 10) + "/" + game + "/" + wantHash
	valid := f.token(t, nil)
	get := func(token string, status int) []byte { return expect(call("GET", path, token, "", "", nil, 0), status) }
	get("", 401)
	expect(call("GET", path, "", cookie, "", nil, 0), 401)
	expect(call("GET", buildPath+"/"+wantHash, valid, "", "", nil, 0), 401)
	expect(call("GET", path, valid, cookie, "", nil, 0), 401)
	expect(call("HEAD", path, valid, "", "", nil, 0), 405)
	expect(call("GET", path+"?other=1", valid, "", "", nil, 0), 404)
	expect(call("GET", strings.Replace(path, "/"+game+"/", "/other-game/", 1), valid, "", "", nil, 0), 404)
	expect(call("GET", strings.TrimSuffix(path, wantHash)+strings.Repeat("a", 128), valid, "", "", nil, 0), 404)
	get(valid, 409)
	if err = recordStoreWorkflowRun(ctx, db, review, runID+1, first); !errors.Is(err, errConflict) {
		t.Fatalf("obsolete dispatch was bound: %v", err)
	}
	if err = recordStoreWorkflowRun(ctx, db, review, runID, next); err != nil {
		t.Fatal(err)
	}
	if err = recordStoreWorkflowRun(ctx, db, review, runID+1, next); !errors.Is(err, errConflict) {
		t.Fatalf("existing run was replaced: %v", err)
	}
	get(f.token(t, map[string]any{"run_id": "50700012346"}), 404)
	get(f.token(t, map[string]any{"iat": time.Now().Add(-2 * time.Minute).Unix()}), 404)

	resp := call("GET", path, valid, "", "", nil, 0)
	h := sha512.New()
	n, err := io.Copy(h, resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || n != largeBuildLimit || resp.ContentLength != n ||
		resp.Header.Get("Cache-Control") != "no-store" || hex.EncodeToString(h.Sum(nil)) != wantHash {
		t.Fatalf("wrong source: status=%d length=%d/%d digest=%x %v", resp.StatusCode, n, resp.ContentLength, h.Sum(nil), err)
	}
	if tools := os.Getenv("ARCLET_ISOLATED_STORE_PUBLISHER_TOOLS"); tools != "" {
		certFile := filepath.Join(t.TempDir(), "local-ca.pem")
		if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); err != nil {
			t.Fatal(err)
		}
		pairCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		pair := exec.CommandContext(pairCtx, "python3", "../tests/store_source_publisher_pair.py")
		pair.Env = append(os.Environ(),
			"ARCLET_TEST_STORE_TOOLS="+tools, "ARCLET_TEST_SOURCE_URL="+srv.URL, "ARCLET_TEST_SOURCE_CA="+certFile,
			"ARCLET_TEST_SOURCE_DIGEST="+wantHash, "ARCLET_TEST_SOURCE_SIZE="+strconv.FormatInt(largeBuildLimit, 10),
			"ARCLET_TEST_SOURCE_REVIEW="+strconv.FormatInt(review, 10), "ARCLET_TEST_SOURCE_FIXTURE_TOKEN="+f.token(t, nil))
		pair.Stdout, pair.Stderr = os.Stdout, os.Stderr
		if err := pair.Run(); err != nil {
			t.Fatalf("publisher client fixture: %v", err)
		}
	}

	sqlExec("DELETE FROM developer_reviewers WHERE account_id=$1", reviewer)
	get(valid, 404)
	sqlExec("INSERT INTO developer_reviewers(account_id) VALUES($1)", reviewer)
	sqlExec("UPDATE developer_submissions SET workflow_failed=true WHERE id=$1", review)
	get(valid, 404)
	sqlExec("UPDATE developer_submissions SET workflow_failed=false WHERE id=$1", review)
	sqlExec("UPDATE developer_large_build_chunks SET data=set_byte(data,0,9) WHERE project=$1 AND sha512=$2 AND part=511", game, wantHash)
	get(valid, 502)
	t.Log("real HTTPS OIDC review-bound source returned intact 128 MiB; owner auth, wrong runs, obsolete approval, revocation and corrupted chunk all denied")
}

func TestStoreSourceDoesNotChangeLegacyPublish(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_STORE_SOURCE") != "1" {
		t.Skip("requires temporary loopback PostgreSQL")
	}
	_, dsn := isolatedLoopbackDSN(t)
	t.Setenv("ARCLET_LISTING_TEST_DSN", dsn)
	t.Run("native_build_fake_github", TestDeveloperBuildUploadCompatibility)
	t.Run("listing_review_no_dispatch", TestDeveloperListingReview)
}
