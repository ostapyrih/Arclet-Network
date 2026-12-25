package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// One upload, two targets, one review: the complete private path from an .arcb
// to the Store dispatch, with only GitHub replaced by a loopback fixture.
func TestSourceReleaseFlow(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_BUILD_CAPABILITY") != "1" {
		t.Skip("requires temporary loopback PostgreSQL")
	}
	db := isolatedLoopbackBuildDB(t)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	account := func(nick string) (id int64) {
		t.Helper()
		if err := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", nick).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return
	}
	const game = "test-game"
	owner, reviewer, stranger := account("SourceOwner"), account("SourceReviewer"), account("SourceStranger")
	cookie, cli, other := secret(32), secret(32), secret(32)
	exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '1 hour')", digest(cookie), owner)
	exec("INSERT INTO developer_cli_tokens(digest,account_id) VALUES($1,$2),($3,$4)", digest(cli), owner, digest(other), stranger)
	exec("INSERT INTO staff(account_id,role) VALUES($1,'reviewer')", reviewer)
	assets := map[string]string{}
	for i, slot := range []string{"screen1", "screen2"} {
		screen := image.NewRGBA(image.Rect(0, 0, 32, 32))
		screen.SetRGBA(0, 0, color.RGBA{R: uint8(i + 1), A: 255})
		var out bytes.Buffer
		if err := png.Encode(&out, screen); err != nil {
			t.Fatal(err)
		}
		assets[slot] = hashHex(out.Bytes()) + ".png"
	}
	shots, _ := json.Marshal(assets)
	exec("INSERT INTO developer_projects(game,owner_id,title,genre,assets) VALUES($1,$2,'Test','puzzle',$3)", game, owner, string(shots))

	var mu sync.Mutex
	objects := map[string][]byte{}
	var dispatched []releaseJob
	refuse := false
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "GET" && r.URL.Path == "/":
			w.Write([]byte(`{"private":true}`))
		case r.Method == "POST" && r.URL.Path == "/dispatches":
			var event struct {
				Type    string     `json:"event_type"`
				Payload releaseJob `json:"client_payload"`
			}
			if err := json.NewDecoder(r.Body).Decode(&event); err != nil || event.Type != "build" {
				t.Errorf("bad dispatch: %v %+v", err, event)
			}
			if refuse {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			dispatched = append(dispatched, event.Payload)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == "PUT":
			var object struct{ Content []byte }
			if err := json.NewDecoder(r.Body).Decode(&object); err != nil {
				t.Error(err)
			}
			objects[r.URL.Path] = object.Content
			w.WriteHeader(http.StatusCreated)
		case r.Method == "GET" && objects[r.URL.Path] != nil:
			w.Write(objects[r.URL.Path])
		default:
			http.NotFound(w, r)
		}
	}))
	defer github.Close()
	t.Setenv("ARCLET_TEST_SIGNING_SEED", strings.Repeat("26", 32))
	store := githubBuilds{api: github.URL, token: "fixture", client: github.Client()}
	releases := developerReleases(db, make(chan struct{}, 1), store, func() {})
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/developer/releases/{game}", releases)
	mux.Handle("GET /api/v1/developer/releases/{game}/{version}", releases)
	mux.Handle("POST /api/v1/developer/releases/{game}/{version}/rebuild", releases)
	mux.Handle("POST /api/v1/developer/releases/{game}/{version}/submit", developerReleaseSubmit(db))
	mux.Handle("GET /api/v1/developer/builds/{game}/{hash}", developerBuildDownload(db, make(chan struct{}, 1), store))
	call := func(method, path, token, content string, body []byte, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/developer/"+path, bytes.NewReader(body))
		if token == cookie {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		} else {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		r.Header.Set("Content-Type", content)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, w.Code, want, w.Body)
		}
		return w
	}
	source := sourceFixture(game, "1.0.0", "0.2.10", "one")
	native := func(target byte, version uint32) []byte {
		return compatibilityFixture(true, func(b []byte) {
			le.PutUint32(b[fxManifest+8:], version)
			b[fxTable] = target
		})
	}

	// Nothing but canonical sources of this exact project gets in.
	call("POST", "releases/"+game, cli, "application/octet-stream", native(2, 0x10000), 415)
	call("POST", "releases/"+game, cli, sourceContent, native(2, 0x10000), 422)
	call("POST", "releases/"+game, other, sourceContent, source, 404)
	call("POST", "releases/"+game, secret(32), sourceContent, source, 401)
	call("POST", "releases/"+game, cli, sourceContent, sourceFixture("other-game", "1.0.0", "0.2.10", ""), 422)
	call("POST", "releases/"+game, cli, sourceContent, sourceFixture(game, "1.0.0", "0.1.9", ""), 422)
	if len(objects) != 0 {
		t.Fatal("a rejected upload reached storage")
	}
	call("POST", "releases/"+game, cli, sourceContent, source, 201)
	call("POST", "releases/"+game, cookie, sourceContent, source, 200)
	call("POST", "releases/"+game, cli, sourceContent, sourceFixture(game, "1.0.0", "0.2.10", "two"), 409)
	if len(objects) != 1 || !bytes.Equal(objects[sourcePath(game, hashHex(source))], source) {
		t.Fatalf("stored %d objects", len(objects))
	}

	advance := func(fails bool) {
		t.Helper()
		if err := advanceReleaseBuilds(t.Context(), db, store); (err != nil) != fails {
			t.Fatal("worker pass:", err)
		}
	}
	states := func(version int, want string) {
		t.Helper()
		got := ""
		for _, target := range releaseRow(t, db, game, version).Targets {
			got += target.Target + "=" + target.Status + " "
		}
		if strings.TrimSpace(got) != want {
			t.Fatalf("targets %q, want %q", got, want)
		}
	}
	refuse = true
	advance(true)
	states(0x10000, "esp32=queued esp32s3=queued")
	refuse = false
	advance(false)
	advance(false)
	states(0x10000, "esp32=building esp32s3=building")
	if len(dispatched) != 2 || dispatched[0].Digest != hashHex(source) || dispatched[0].Attempt != 1 {
		t.Fatalf("one dispatch per target expected: %+v", dispatched)
	}

	finish := func(digest, target string, attempt int, blob []byte, failure string) {
		mu.Lock()
		defer mu.Unlock()
		result := releaseResult{Schema: 1, Digest: digest, Target: target, Error: failure}
		if failure == "" {
			result.SHA512, result.Bytes, result.Compiler = hashHex(blob), int64(len(blob)), "xtensa-esp-elf-g++ 14.2.0"
			objects["/contents/builds/"+game+"/"+result.SHA512+".arc"] = blob
		}
		raw, _ := json.Marshal(result)
		objects[fmt.Sprintf("/contents/results/%s/%s/%d-%s.json", game, digest, attempt, target)] = raw
	}
	submit := func(token string, want int, text string) {
		t.Helper()
		if got := call("POST", "releases/"+game+"/1.0.0/submit", token, "", nil, want).Body.String(); !strings.Contains(got, text) {
			t.Fatalf("submit: %q, want %q", got, text)
		}
	}
	esp32, s3 := native(1, 0x10000), native(2, 0x10000)
	finish(hashHex(source), "esp32", 1, esp32, "")
	// The worker returned the wrong architecture, then a compiler error.
	finish(hashHex(source), "esp32s3", 1, esp32, "")
	advance(false)
	states(0x10000, "esp32=built esp32s3=failed")
	call("POST", "releases/"+game+"/1.0.0/rebuild", cli, "", nil, 200)
	states(0x10000, "esp32=built esp32s3=queued")
	submit(cli, 409, "still being built")
	advance(false)
	finish(hashHex(source), "esp32s3", 2, nil, "main.cpp:1: error: boom")
	advance(false)
	if got := releaseRow(t, db, game, 0x10000).Targets[1]; got.Status != "failed" || got.Error != "main.cpp:1: error: boom" {
		t.Fatalf("author does not see the compiler error: %+v", got)
	}
	call("POST", "releases/"+game+"/1.0.0/rebuild", cookie, "", nil, 200)
	exec("UPDATE developer_builds SET test_shared=true WHERE project=$1", game)
	advance(false)
	finish(hashHex(source), "esp32s3", 3, s3, "")
	advance(false)
	states(0x10000, "esp32=built esp32s3=built")
	if len(dispatched) != 4 {
		t.Fatalf("a finished target was built again: %d dispatches", len(dispatched))
	}
	var shared, permits int
	if err := db.QueryRow("SELECT count(*) FILTER (WHERE test_shared),count(test_permit) FROM developer_builds WHERE project=$1", game).Scan(&shared, &permits); err != nil || shared != 2 || permits != 2 {
		t.Fatalf("shared %d permits %d: %v", shared, permits, err)
	}
	if got := call("GET", "builds/"+game+"/"+hashHex(s3), cli, "", nil, 200); !bytes.Equal(got.Body.Bytes(), s3) {
		t.Fatal("download is not the exact server build")
	}
	call("GET", "builds/"+game+"/"+hashHex(s3), other, "", nil, 404)

	// A console test picks the binary of that console, never another one.
	device := digest(secret(32))
	var console int64
	if err := db.QueryRow("INSERT INTO consoles(device,owner_id,seen) VALUES($1,$2,now()) RETURNING number", device, owner).Scan(&console); err != nil {
		t.Fatal(err)
	}
	test := func() (string, error) {
		tx, err := db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := queueTest(t.Context(), tx, owner, request{Game: game, Code: hashHex(source), Console: console}, &result{}); err != nil {
			return "", err
		}
		var hash string
		err = tx.QueryRow("SELECT build_hash FROM commands WHERE device=$1", device).Scan(&hash)
		return hash, err
	}
	if _, err := test(); err != errTestTarget {
		t.Fatalf("unknown console architecture: %v", err)
	}
	for target, blob := range map[string][]byte{"esp32": esp32, "esp32s3": s3} {
		exec("UPDATE consoles SET target=$2 WHERE device=$1", device, target)
		if hash, err := test(); err != nil || hash != hashHex(blob) {
			t.Fatalf("%s console got %s: %v", target, hash, err)
		}
	}

	// One review covers both exact binaries and dispatches both to the Store.
	submit(other, 404, "")
	exec("UPDATE developer_projects SET genre=NULL,assets=assets-'screen2' WHERE game=$1", game)
	submit(cli, 409, "choose a category and add at least two different screenshots")
	exec("UPDATE developer_projects SET genre='puzzle',assets=$2 WHERE game=$1", game, string(shots))
	submit(cli, 200, hashHex(source))
	submit(cli, 200, hashHex(source))
	var reviews int
	if err := db.QueryRow("SELECT count(*) FROM developer_submissions").Scan(&reviews); err != nil || reviews != 1 {
		t.Fatalf("repeated submit made %d reviews: %v", reviews, err)
	}
	t.Setenv("ARCLET_ENV", "production")
	t.Setenv("DEVELOPER_STORE_TOKEN", "test-not-used-for-network")
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	act := func(uid int64, in request) result {
		t.Helper()
		var out result
		if err := developerProject(t.Context(), tx, uid, in, &out); err != nil {
			t.Fatal(in.Action, err)
		}
		return out
	}
	review := func(in request) result {
		t.Helper()
		var out result
		if err := adminAction(t.Context(), tx, reviewer, in, &out); err != nil {
			t.Fatal(in.Action, err)
		}
		return out
	}
	var project struct {
		Builds []struct {
			Target string `json:"target"`
			Digest string `json:"release_digest"`
		} `json:"builds"`
		Uploads []json.RawMessage `json:"uploads"`
	}
	if err := json.Unmarshal(act(owner, request{Action: "get", Game: game}).Developer, &project); err != nil ||
		len(project.Builds) != 2 || project.Builds[0].Digest != hashHex(source) || len(project.Uploads) != 1 {
		t.Fatalf("project view: %+v %v", project, err)
	}
	var queue []struct {
		ID     int64  `json:"id"`
		SHA512 string `json:"sha512"`
		Builds []struct{ Target, SHA512 string }
	}
	if err := json.Unmarshal(review(request{Action: "queue"}).Admin, &queue); err != nil || len(queue) != 1 || len(queue[0].Builds) != 2 || queue[0].SHA512 != hashHex(source) {
		t.Fatalf("review queue: %+v %v", queue, err)
	}
	var record struct {
		SourceDigest string `json:"source_digest"`
		Version      int
		Builds       map[string]struct {
			SHA512        string
			Bytes         int
			Compatibility *buildCompatibility
		}
	}
	published := review(request{Action: "publish", Job: queue[0].ID})
	if err := json.Unmarshal(published.Admin, &record); err != nil || record.SourceDigest != hashHex(source) || record.Version != 0x10000 ||
		len(record.Builds) != 2 || record.Builds["esp32"].SHA512 != hashHex(esp32) || record.Builds["esp32s3"].SHA512 != hashHex(s3) ||
		record.Builds["esp32"].Compatibility == nil || published.storeDispatchAt.IsZero() {
		t.Fatalf("Store record: %s %v", published.Admin, err)
	}
}

func TestReleaseBuildTimeoutAndDamage(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_BUILD_CAPABILITY") != "1" {
		t.Skip("requires temporary loopback PostgreSQL")
	}
	db := isolatedLoopbackBuildDB(t)
	if _, err := db.Exec(`INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES('Timeout','','','');
	 INSERT INTO developer_projects(game,owner_id,title) SELECT 'test-game',id,'Test' FROM accounts`); err != nil {
		t.Fatal(err)
	}
	pkg, err := readSourcePackage(sourceFixture("test-game", "1.0.0", "0.2.10", ""))
	if err != nil {
		t.Fatal(err)
	}
	var owner int64
	if err := db.QueryRow("SELECT id FROM accounts").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if err := recordRelease(t.Context(), db, owner, pkg, 1); err != nil {
		t.Fatal(err)
	}
	result, _ := json.Marshal(releaseResult{Schema: 1, Digest: pkg.Digest, Target: "esp32s3", SHA512: strings.Repeat("a", 128), Bytes: 5})
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST":
			w.WriteHeader(204)
		case strings.HasSuffix(r.URL.Path, "1-esp32s3.json"):
			w.Write(result)
		case strings.HasSuffix(r.URL.Path, ".arc"):
			w.Write([]byte("other"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer github.Close()
	store := githubBuilds{api: github.URL, token: "fixture", client: github.Client()}
	if err := advanceReleaseBuilds(t.Context(), db, store); err != nil {
		t.Fatal(err)
	}
	targets := releaseRow(t, db, "test-game", 0x10000).Targets
	if targets[0].Status != "building" || targets[1].Status != "failed" {
		t.Fatalf("damaged bytes were trusted: %+v", targets)
	}
	if _, err := db.Exec("UPDATE developer_release_targets SET changed_at=now()-$1::interval", (releaseBuildTimeout + time.Minute).String()); err != nil {
		t.Fatal(err)
	}
	if err := advanceReleaseBuilds(t.Context(), db, store); err != nil {
		t.Fatal(err)
	}
	if targets = releaseRow(t, db, "test-game", 0x10000).Targets; targets[0].Status != "failed" || targets[0].Error == "" {
		t.Fatalf("a silent worker blocks its author: %+v", targets)
	}
}
