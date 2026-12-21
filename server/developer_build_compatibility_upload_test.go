package main

import (
	"bytes"
	"context"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Use only a disposable, freshly migrated database. All package storage calls
// are intercepted by the local server.
func TestDeveloperBuildUploadCompatibility(t *testing.T) {
	for _, sdk := range []struct {
		name  string
		patch uint16
	}{{"0.2.0", 0}, {"0.2.1", 1}} {
		t.Run(sdk.name, func(t *testing.T) {
			if os.Getenv("ARCLET_ISOLATED_BUILD_CAPABILITY") == "1" {
				testDeveloperBuildUploadCompatibility(t, isolatedLoopbackBuildDB(t), sdk.name, sdk.patch)
				return
			}
			if sdk.patch != 0 {
				t.Skip("second SDK fixture requires its own database; use ARCLET_ISOLATED_BUILD_CAPABILITY=1")
			}
			dsn := os.Getenv("ARCLET_LISTING_TEST_DSN")
			if dsn == "" {
				t.Skip("requires disposable migrated PostgreSQL")
			}
			db, err := sql.Open("postgres", dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			testDeveloperBuildUploadCompatibility(t, db, sdk.name, sdk.patch)
		})
	}
}

func testDeveloperBuildUploadCompatibility(t *testing.T, db *sql.DB, pin string, patch uint16) {
	validPackage := compatibilityFixture(true, func(b []byte) { le.PutUint16(b[fxSDK+4:], patch) })
	wrongABI := compatibilityFixture(true, func(b []byte) {
		le.PutUint16(b[fxSDK+4:], patch)
		le.PutUint16(b[fxSegmentMinor:], 1)
	})
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	account := func(nick string) int64 {
		var id int64
		if err := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", nick).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	owner, reviewer := account("CompatOwner"), account("CompatReviewer")
	game := "test-game"
	token := strings.Repeat("a", 64)
	exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '1 hour')", digest(token), owner)
	cli := strings.Repeat("b", 64)
	exec("INSERT INTO developer_cli_tokens(digest,account_id) VALUES($1,$2)", digest(cli), owner)
	exec("INSERT INTO developer_reviewers VALUES($1)", reviewer)
	// The normal review requires two screenshots. Use real hashed PNG assets
	// that the Store can materialize with the exact dispatch, without a fixture override.
	assets := map[string]string{}
	screens := map[string][]byte{}
	for i, slot := range []string{"screen1", "screen2"} {
		screen := image.NewRGBA(image.Rect(0, 0, 32, 32))
		screen.SetRGBA(0, 0, color.RGBA{R: uint8(i + 1), A: 255})
		var pngBytes bytes.Buffer
		if err := png.Encode(&pngBytes, screen); err != nil {
			t.Fatal(err)
		}
		sum := sha512.Sum512(pngBytes.Bytes())
		name := hex.EncodeToString(sum[:]) + ".png"
		assets[slot], screens[name] = name, pngBytes.Bytes()
	}
	assetsJSON, err := json.Marshal(assets)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO developer_projects(game,owner_id,title,genre,assets)
  VALUES($1,$2,'Test','puzzle',$3)`, game, owner, string(assetsJSON))

	calls := 0
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch {
		case r.Method == "GET" && r.URL.Path == "/":
			w.Write([]byte(`{"private":true}`))
		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/contents/builds/test-game/"):
			var insert struct{ Content []byte }
			if err := json.NewDecoder(r.Body).Decode(&insert); err != nil || !bytes.Equal(insert.Content, validPackage) {
				t.Errorf("wrong package reached storage: %v", err)
			}
			w.WriteHeader(http.StatusCreated)
		default:
			t.Errorf("unexpected build storage request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer mock.Close()
	handler := developerBuildsWithStore(db, make(chan struct{}, 1), githubBuilds{api: mock.URL, token: "local-test-only", client: mock.Client()})
	post := func(blob []byte, useCLI bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/developer/builds/"+game, bytes.NewReader(blob))
		req.SetPathValue("game", game)
		req.Header.Set("Content-Type", "application/octet-stream")
		if useCLI {
			req.Header.Set("Authorization", "Bearer "+cli)
		} else {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		return out
	}
	invalid := post(compatibilityFixture(false, nil)[:compatTestEnd], false)
	if invalid.Code != 422 || !strings.Contains(invalid.Body.String(), "signature envelope") || calls != 0 {
		t.Fatalf("invalid upload reached storage or lacked actionable error: %d %q / %d calls", invalid.Code, invalid.Body, calls)
	}
	for _, useCLI := range []bool{false, true} {
		contradictory := post(inspectedPackageFixture(0, serviceWASMFixture(true, false), 0, 0, nil), useCLI)
		if contradictory.Code != 422 || !strings.Contains(contradictory.Body.String(), "needs a Sessions policy") || calls != 0 {
			t.Fatalf("contradictory upload using CLI=%v reached storage: %d %q / %d calls", useCLI, contradictory.Code, contradictory.Body, calls)
		}
	}
	for _, useCLI := range []bool{false, true} {
		retired := post(compatibilityFixture(true, func(b []byte) { le.PutUint16(b[4:], 0) }), useCLI)
		if retired.Code != 422 || !strings.Contains(retired.Body.String(), "pre-release Arclet ABI") || calls != 0 {
			t.Fatalf("retired build reached storage via CLI=%v: %d %q", useCLI, retired.Code, retired.Body)
		}
	}
	if wrong := post(wrongABI, true); wrong.Code != 422 || !strings.Contains(wrong.Body.String(), "Arclet ABI") || calls != 0 {
		t.Fatalf("wrong ABI reached storage: %d / %d calls", wrong.Code, calls)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM developer_builds WHERE project=$1", game).Scan(&count); err != nil || count != 0 {
		t.Fatalf("invalid upload was persisted: %d %v", count, err)
	}
	t.Setenv("ARCLET_TEST_SIGNING_SEED", strings.Repeat("26", 32))
	valid := post(validPackage, false)
	var body struct {
		SHA512        string              `json:"sha512"`
		Compatibility *buildCompatibility `json:"compatibility"`
		Inspection    *packageInspection  `json:"package_inspection"`
	}
	if err := json.Unmarshal(valid.Body.Bytes(), &body); err != nil || valid.Code != 200 || calls != 2 || body.Compatibility == nil || body.Compatibility.MinSystem != "0.2.1" || !buildHash.MatchString(body.SHA512) {
		t.Fatalf("valid upload did not reach storage: %d %q / %d calls (%v)", valid.Code, valid.Body, calls, err)
	}
	if body.Inspection == nil || body.Inspection.NativeABI != "1.0" || body.Inspection.Signature != "embedded_key_verified" {
		t.Fatalf("upload omitted server inspection: %+v", body.Inspection)
	}
	var stored, inspected string
	if err := db.QueryRow("SELECT compatibility->>'sdk_version',package_inspection->>'native_abi' FROM developer_builds WHERE project=$1 AND sha512=$2", game, body.SHA512).Scan(&stored, &inspected); err != nil || stored != pin || inspected != "1.0" {
		t.Fatalf("metadata not attached to its exact digest: %s %s %v", stored, inspected, err)
	}
	permit := func() ([]byte, time.Time, time.Time) {
		t.Helper()
		var value []byte
		var issued, expires time.Time
		if err := db.QueryRow(`SELECT test_permit,test_signed_at,test_expires_at FROM developer_builds
 WHERE project=$1 AND sha512=$2`, game, body.SHA512).Scan(&value, &issued, &expires); err != nil {
			t.Fatal(err)
		}
		return value, issued, expires
	}
	before, start, end := permit()
	if len(before) != 180 || end.Sub(start) != 28*24*time.Hour {
		t.Fatalf("upload missed the exact 28-day signing period: %v / %d", end.Sub(start), len(before))
	}
	t.Setenv("ARCLET_TEST_SIGNING_SEED", strings.Repeat("27", 32))
	if retry := post(validPackage, true); retry.Code != 200 {
		t.Fatalf("identical retry failed: %s", retry.Body)
	}
	after, start2, end2 := permit()
	if !bytes.Equal(before, after) || !start.Equal(start2) || !end.Equal(end2) {
		t.Fatal("retrying the same uploaded bytes extended or reissued their permit")
	}
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	t.Setenv("ARCLET_ENV", "production")
	t.Setenv("DEVELOPER_STORE_TOKEN", "test-not-used-for-network")
	call := func(uid int64, in request) result {
		t.Helper()
		var out result
		if err := developerProject(ctx, tx, uid, in, &out); err != nil {
			t.Fatal(in.Action, err)
		}
		return out
	}
	if out := call(owner, request{Action: "get", Game: game}); !bytes.Contains(out.Developer, []byte(pin)) || !bytes.Contains(out.Developer, []byte("package_inspection")) {
		t.Fatal("owner build details omitted compatibility")
	}
	// Old rows are retained, but a new review or publish may not consume them.
	oldHash := strings.Repeat("c", 128)
	if _, err := tx.Exec(`INSERT INTO developer_builds(project,sha512,version,bytes,architectures,compatibility)
	 VALUES($1,$2,131072,1,'ESP32','{"sdk_version":"0.1.3"}')`, game, oldHash); err != nil {
		t.Fatal(err)
	}
	if err := developerProject(ctx, tx, owner, request{Action: "submit", Game: game, Code: oldHash}, &result{}); err != currentGameSDKRequired {
		t.Fatalf("old submission: %v", err)
	}
	var oldReview int64
	if err := tx.QueryRow(`INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets)
	 VALUES($1,$2,'Old','','Old','','{}') RETURNING id`, game, oldHash).Scan(&oldReview); err != nil {
		t.Fatal(err)
	}
	if err := developerProject(ctx, tx, reviewer, request{Action: "publish", Job: oldReview}, &result{}); err != currentGameSDKRequired {
		t.Fatalf("old approval: %v", err)
	}
	if _, err := tx.Exec("UPDATE developer_submissions SET status='changes' WHERE id=$1", oldReview); err != nil {
		t.Fatal(err)
	}
	call(owner, request{Action: "submit", Game: game, Code: body.SHA512})
	var queue []struct {
		ID            int64               `json:"id"`
		SHA512        string              `json:"sha512"`
		Compatibility *buildCompatibility `json:"compatibility"`
	}
	if err := json.Unmarshal(call(reviewer, request{Action: "queue"}).Developer, &queue); err != nil || len(queue) != 1 || queue[0].SHA512 != body.SHA512 || queue[0].Compatibility == nil || queue[0].Compatibility.MinSystem != "0.2.1" {
		t.Fatalf("review omitted immutable metadata: %+v (%v)", queue, err)
	}
	dispatched := call(reviewer, request{Action: "publish", Job: queue[0].ID})
	if dispatched.storeDispatchAt.IsZero() {
		t.Fatal("Store dispatch omitted committed generation")
	}
	if err := json.Unmarshal(dispatched.Developer, &body); err != nil || body.SHA512 != queue[0].SHA512 || body.Compatibility == nil || body.Compatibility.SDKVersion != pin {
		t.Fatalf("Store dispatch omitted frozen compatibility: %+v (%v)", body, err)
	}
	if out := os.Getenv("ARCLET_COMPAT_FLOW_OUT"); out != "" {
		for name, data := range map[string][]byte{"valid.arc": validPackage, "wrong-abi.arc": wrongABI, "review.json": dispatched.Developer} {
			if err := os.WriteFile(filepath.Join(out, pin+"-"+name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		for name, data := range screens {
			if err := os.WriteFile(filepath.Join(out, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}

}
