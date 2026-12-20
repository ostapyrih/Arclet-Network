//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestArchiveStoreFromOwnerToSignedV2Publication(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_ARCHIVE_RELEASE") != "1" {
		t.Skip("requires temporary loopback PostgreSQL")
	}
	db := isolatedLoopbackBuildDB(t)
	ctx := t.Context()
	const game = "test-game"
	const commit = "dddddddddddddddddddddddddddddddddddddddd"
	for k, v := range map[string]string{"ARCLET_ENV": "production", "ARCLET_PRIVATE_LARGE_BUILDS": "1", "ARCLET_STORE_LARGE_PUBLISH": "0",
		"ARCLET_STORE_SOURCE_FETCH": "1", "ARCLET_STORE_SOURCE_REPOSITORY_ID": sourceFixtureRepo, "ARCLET_STORE_SOURCE_WORKFLOW_SHA": "",
		"ARCLET_STORE_SOURCE_REUSABLE_SHA": commit, "ARCLET_STORE_V2_RECONCILE": "1", "DEVELOPER_STORE_TOKEN": "fixture"} {
		t.Setenv(k, v)
	}
	sqlExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	user := func(nick string) (int64, string) {
		t.Helper()
		var id int64
		if err := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", nick).Scan(&id); err != nil {
			t.Fatal(err)
		}
		cookie := secret(32)
		sqlExec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '1 hour')", digest(cookie), id)
		return id, cookie
	}
	owner, ownerCookie := user("ArchiveOwner")
	reviewer, reviewerCookie := user("ArchiveReviewer")
	_, outsiderCookie := user("ArchiveOutsider")
	sqlExec("INSERT INTO developer_reviewers(account_id) VALUES($1)", reviewer)
	sqlExec(`INSERT INTO developer_projects(game,owner_id,title,genre,assets)
 VALUES($1,$2,'Big resources','puzzle','{"screen1":"one","screen2":"two"}')`, game, owner)
	dir := t.TempDir()
	filename := filepath.Join(dir, "archive.arc")
	wantHash := largeARCFixture(t, filename, largeBuildLimit)
	sourceFile, err := os.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer sourceFile.Close()

	var dispatches atomic.Int32
	runID, _ := parseStoreSourceID(sourceFixtureRun)
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dispatches.Add(1)
		var in struct {
			Ref    string
			Inputs map[string]string
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || r.URL.Path != "/actions/workflows/publish.yml/dispatches" ||
			r.Method != "POST" || r.Header.Get("Authorization") != "Bearer fixture" || in.Ref != "main" ||
			in.Inputs["archived_source_bytes"] != "134217728" {
			t.Errorf("invalid authorized dispatch body: %+v (%v)", in, err)
			http.Error(w, "bad fixture", 400)
			return
		}
		var reviewed struct {
			ID           int64
			Game, SHA512 string
			ArchiveBytes *int64 `json:"archived_source_bytes"`
		}
		if err := json.Unmarshal([]byte(in.Inputs["release"]), &reviewed); err != nil ||
			reviewed.ID < 1 || reviewed.Game != game || reviewed.SHA512 != wantHash || reviewed.ArchiveBytes != nil {
			t.Errorf("invalid immutable release tuple: %+v (%v)", reviewed, err)
			http.Error(w, "bad fixture", 400)
			return
		}
		var before bool
		err := db.QueryRow(`SELECT status='approved' AND workflow_run IS NULL AND archive_source_bytes=134217728
 AND archive_final_bytes=134217728 AND sha512=$2 FROM developer_submissions WHERE id=$1`, reviewed.ID, wantHash).Scan(&before)
		if err != nil || !before {
			t.Errorf("uncommitted reviewer dispatch visible to GitHub: %v %v", before, err)
		}
		json.NewEncoder(w).Encode(map[string]int64{"workflow_run_id": runID})
	}))
	defer github.Close()
	oidc := newSourceOIDCFixture(t)
	oidc.workload.workflowSHA = ""
	oidc.workload.reusableSHA = commit
	token := func(delta map[string]any) string {
		claims := map[string]any{"job_workflow_ref": storeSourceReusable + commit, "job_workflow_sha": commit}
		for k, v := range delta {
			claims[k] = v
		}
		return oidc.token(t, claims)
	}
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identityWithStoreDispatcher(db, nil, func(ctx context.Context, jsonBody json.RawMessage, size int64) (int64, error) {
		return dispatchStoreWith(ctx, githubBuilds{api: github.URL, token: "fixture", client: github.Client()}, jsonBody, size)
	}))
	mux.Handle("POST /api/v1/developer/builds/{game}", developerBuildsWithStore(db, make(chan struct{}, 1), githubBuilds{}))
	mux.Handle("GET "+storeSourcePath, storeSourceHTTP(db, oidc.workload))
	mux.Handle("POST /api/v1/developer/services/{game}", serviceSettings(db))
	mux.Handle("GET /id/", http.StripPrefix("/id/", http.FileServer(http.Dir("../web/dist"))))
	mux.HandleFunc("GET /developer/", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "../web/index.html") })
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	send := func(method, path, cookie, bearer, media string, r io.Reader, size int64) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, r)
		if err != nil {
			t.Fatal(err)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		req.Header.Set("Content-Type", media)
		req.ContentLength = size
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	expect := func(r *http.Response, status int) []byte {
		t.Helper()
		defer r.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(r.Body, 32768))
		if err != nil || r.StatusCode != status {
			t.Fatalf("HTTP %d want %d: %s (%v)", r.StatusCode, status, raw, err)
		}
		return raw
	}
	action := func(cookie string, data map[string]any, status int) []byte {
		t.Helper()
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		return expect(send("POST", "/api/v1/id/developer", cookie, "", "application/json", bytes.NewReader(raw), int64(len(raw))), status)
	}
	upload := expect(send("POST", "/api/v1/developer/builds/"+game, ownerCookie, "", "application/octet-stream", sourceFile, largeBuildLimit), 200)
	if !bytes.Contains(upload, []byte(wantHash)) {
		t.Fatal("archive upload returned wrong source SHA")
	}
	submit := map[string]any{"action": "submit", "game": game, "code": wantHash}
	browserOn := os.Getenv("ARCLET_ARCHIVE_RELEASE_BROWSER") == "1" && os.Getenv("CHROMIUM") != ""
	browse := func(mode, cookie string) {
		t.Helper()
		local, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		pin := sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo)
		p := exec.CommandContext(local, "python3", "../tests/archive_store_submit_browser.py", mode)
		p.Env = append(os.Environ(), "ARCLET_ARCHIVE_TEST_URL="+srv.URL, "ARCLET_ARCHIVE_TEST_SHA512="+wantHash,
			"ARCLET_ARCHIVE_TEST_SPKI="+base64.StdEncoding.EncodeToString(pin[:]), "ARCLET_ARCHIVE_TEST_COOKIE="+cookie)
		if out, err := p.CombinedOutput(); err != nil {
			t.Fatalf("real %s browser: %v\n%s", mode, err, out)
		} else {
			t.Log(string(out))
		}
	}
	action(ownerCookie, submit, 503)
	t.Setenv("ARCLET_STORE_LARGE_PUBLISH", "1")
	action(outsiderCookie, submit, 409) // Existing owner lookup deliberately hides other projects.
	sqlExec(`UPDATE developer_builds SET package_inspection=jsonb_set(package_inspection,'{signature_verification}','"envelope_only"') WHERE project=$1 AND sha512=$2`, game, wantHash)
	if raw := action(ownerCookie, submit, 422); !bytes.Contains(raw, []byte(errArchiveStoreOversize.Error())) {
		t.Fatalf("wrong final envelope denial: %s", raw)
	}
	sqlExec(`UPDATE developer_builds SET package_inspection=jsonb_set(package_inspection,'{signature_verification}','"embedded_key_verified"') WHERE project=$1 AND sha512=$2`, game, wantHash)
	if browserOn {
		browse("submit", ownerCookie)
	} else {
		action(ownerCookie, submit, 200)
	}
	var review int64
	if err := db.QueryRow(`SELECT id FROM developer_submissions WHERE project=$1 AND sha512=$2 AND status='review'
 AND archive_source_bytes=134217728 AND archive_final_bytes=134217728`, game, wantHash).Scan(&review); err != nil {
		t.Fatal(err)
	}
	publish := map[string]any{"action": "publish", "job": review}
	publish["archived_source_bytes"] = 123
	action(reviewerCookie, publish, 400)
	delete(publish, "archived_source_bytes")
	action(ownerCookie, publish, 401)
	t.Setenv("ARCLET_STORE_V2_RECONCILE", "0")
	action(reviewerCookie, publish, 503)
	t.Setenv("ARCLET_STORE_V2_RECONCILE", "1")
	if dispatches.Load() != 0 {
		t.Fatal("sent a disabled or unauthorized dispatch")
	}
	if browserOn {
		browse("approve", reviewerCookie)
	} else {
		action(reviewerCookie, publish, 200)
	}
	if dispatches.Load() != 1 {
		t.Fatalf("expected one stubbed dispatch, got %d", dispatches.Load())
	}
	action(reviewerCookie, publish, 409)
	if dispatches.Load() != 1 {
		t.Fatal("duplicate dispatch")
	}
	path := "/api/v1/internal/store-builds/" + strconv.FormatInt(review, 10) + "/" + game + "/" + wantHash
	expect(send("GET", path, ownerCookie, "", "", nil, 0), 401)
	expect(send("GET", path, "", token(map[string]any{"run_id": "50700012346"}), "", nil, 0), 404)
	expect(send("GET", path, "", token(map[string]any{"job_workflow_ref": storeSourceReusable + storeSourceRef}), "", nil, 0), 403)
	resp := send("GET", path, "", token(nil), "", nil, 0)
	h := sha512.New()
	n, err := io.Copy(h, resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || n != largeBuildLimit || resp.ContentLength != n || hex.EncodeToString(h.Sum(nil)) != wantHash {
		t.Fatalf("approved source: HTTP %d %d/%d (%v)", resp.StatusCode, n, resp.ContentLength, err)
	}

	// Build a real final signed fixture (throwaway Store key), recording the
	// same digest and final byte count that the workflow would publish.
	catalog := newNativeV2Fixture(t, review, 0)
	signed, err := os.CreateTemp(dir, "store-signed-*")
	if err != nil {
		t.Fatal(err)
	}
	defer signed.Close()
	const unsigned = largeBuildLimit - 200
	source, err := os.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if _, err = io.CopyN(signed, source, unsigned); err != nil {
		t.Fatal(err)
	}
	if _, err = signed.Write(catalog.cert); err != nil {
		t.Fatal(err)
	}
	mapped, unmap, err := mapStagedBuild(signed, unsigned+128)
	if err != nil {
		t.Fatal(err)
	}
	signature := ed25519.Sign(catalog.publisher, mapped)
	unmap()
	approvedKey := catalog.publisher.Public().(ed25519.PublicKey)
	if _, err = signed.Write(append(append([]byte("ARSG"), approvedKey[:4]...), signature...)); err != nil {
		t.Fatal(err)
	}
	if _, err = signed.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	h.Reset()
	n, err = io.Copy(h, signed)
	if err != nil || n != largeBuildLimit {
		t.Fatal("bad signed final size", n, err)
	}
	finalHash := hex.EncodeToString(h.Sum(nil))
	if finalHash == wantHash {
		t.Fatal("publication must identify the replacement signature as a separate final digest")
	}
	for k, v := range catalog.objects {
		key := strings.ReplaceAll(k, nativeFixtureID, game)
		str := strings.NewReplacer(nativeFixtureID, game, nativeFixtureSource, wantHash, nativeFixtureServed, finalHash, "0.2.8", "1.0.0").Replace(string(v))
		if key != k {
			delete(catalog.objects, k)
		}
		catalog.objects[key] = []byte(str)
	}
	status := func(want string) {
		t.Helper()
		var got string
		if err := db.QueryRow("SELECT status FROM developer_submissions WHERE id=$1", review).Scan(&got); err != nil || got != want {
			t.Fatalf("got %s want %s: %v", got, want, err)
		}
	}
	// A signed catalog with the wrong expected final size can't close the review.
	page := "v2/" + nativeFixtureRevision + "/pages/1.json"
	detail := "v2/" + nativeFixtureRevision + "/games/" + game + ".json"
	pageRaw, detailRaw := catalog.objects[page], catalog.objects[detail]
	catalog.objects[page] = bytes.ReplaceAll(pageRaw, []byte("134217728"), []byte("134217727"))
	catalog.objects[detail] = bytes.ReplaceAll(detailRaw, []byte("134217728"), []byte("134217727"))
	if err = syncDeveloperReleases(ctx, db, catalog.root, catalog.get, true); err != nil {
		t.Fatal(err)
	}
	status("approved")
	catalog.objects[page], catalog.objects[detail] = pageRaw, detailRaw
	if err = syncDeveloperReleases(ctx, db, catalog.root, catalog.get, true); err != nil {
		t.Fatal(err)
	}
	status("published")
	t.Log("owner upload and submit -> authorized reviewer -> stub dispatch carrying only database size -> immutable reusable OIDC -> real 128 MiB final digest -> verified v2 published")
}
