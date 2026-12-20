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
	"strings"
	"testing"
	"time"
)

func TestStageNativeBuildExactBounds(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	f, n, digest, clean, err := stageBuild(strings.NewReader("abcd"), -1, 4)
	if err != nil {
		t.Fatal(err)
	}
	want := sha512.Sum512([]byte("abcd"))
	if n != 4 || digest != hex.EncodeToString(want[:]) {
		t.Fatalf("bad staged metadata: %d %q", n, digest)
	}
	got, err := io.ReadAll(f)
	if err != nil || string(got) != "abcd" {
		t.Fatalf("stage content: %q, %v", got, err)
	}
	clean()
	for _, tc := range []struct {
		actual   string
		declared int64
	}{
		{"abcde", -1}, {"abc", 9}, {"abc", 4}, {"", -1},
	} {
		f, _, _, clean, err := stageBuild(strings.NewReader(tc.actual), tc.declared, 4)
		clean()
		if f != nil || err == nil {
			t.Fatalf("invalid input accepted: %+v", tc)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("stage file leaked: %v / %v", entries, err)
	}
}

func largeARCFixture(t *testing.T, path string, size int64) (nameHash string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	body := compatibilityFixture(false, nil)[:compatTestEnd]
	body[fxTable+3] = 3 // Native code plus file-backed (XIP2) resources
	const trailerSize = 200
	databytes := uint32(size - compatTestEnd - trailerSize)
	le.PutUint32(body[fxTable+16:], databytes)
	xip := make([]byte, 16)
	copy(xip, "XIP2")
	ramOffset := databytes &^ 15
	le.PutUint32(xip[4:], ramOffset) // writable data ends where it begins here
	le.PutUint32(xip[8:], ramOffset-16)
	le.PutUint32(xip[12:], ramOffset)
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{27}, 32))
	pub := key.Public().(ed25519.PublicKey)
	cert := make([]byte, 128)
	copy(cert, "ARCC")
	copy(cert[8:], pub)
	for at, data := range map[int64][]byte{
		0: append(body, xip...), size - trailerSize: cert,
		int64(largeBuildChunk): []byte("first resource sentinel"),
		size - 4096:            []byte("last resource sentinel"),
	} {
		if _, err := f.WriteAt(data, at); err != nil {
			t.Fatal(err)
		}
	}
	read, unmap, err := mapStagedBuild(f, size)
	if err != nil {
		t.Fatal(err)
	}
	defer unmap()
	sig := ed25519.Sign(key, read[:size-72])
	tail := append(append([]byte("ARSG"), pub[:4]...), sig...)
	if _, err := f.WriteAt(tail, size-72); err != nil {
		t.Fatal(err)
	}
	h := sha512.New()
	if n, err := io.Copy(h, f); n != size || err != nil {
		t.Fatalf("wrong fixture size %d: %v", n, err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestDeveloperLargeNativeBuildHTTP(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_NATIVE_128") != "1" {
		t.Skip("requires isolated loopback PostgreSQL; optional real Chromium")
	}
	t.Setenv("ARCLET_ENV", "development")
	t.Setenv("ARCLET_PRIVATE_LARGE_BUILDS", "0")
	t.Setenv("ARCLET_STORE_LARGE_PUBLISH", "0")
	t.Setenv("ARCLET_TEST_SIGNING_SEED", strings.Repeat("26", 32))
	db := isolatedLoopbackBuildDB(t)
	execSQL := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	account := func(nick string) (int64, string) {
		t.Helper()
		var id int64
		err := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", nick).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		cookie := secret(32)
		execSQL("INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '1 hour')", digest(cookie), id)
		return id, cookie
	}
	owner, cookie := account("LargeOwner")
	tester, guest := account("LargeTester")
	const game = "test-game"
	execSQL(`INSERT INTO developer_projects(game,owner_id,title,genre,assets)
 VALUES($1,$2,'Big resources','puzzle','{"screen1":"one","screen2":"two"}')`, game, owner)
	execSQL("INSERT INTO developer_testers(project,account_id) VALUES($1,$2)", game, tester)

	small := compatibilityFixture(true, nil)
	smallHash := sha512.Sum512(small)
	fileHash := hex.EncodeToString(smallHash[:])
	git := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/" {
			io.WriteString(w, `{"private":true}`)
			return
		}
		if r.URL.Path != "/contents/builds/"+game+"/"+fileHash+".arc" {
			t.Error("large build was routed to GitHub")
			http.NotFound(w, r)
			return
		}
		if r.Method == "PUT" {
			var in struct{ Content []byte }
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !bytes.Equal(in.Content, small) {
				t.Errorf("legacy contents upload: %v (%d bytes)", err, len(in.Content))
			}
			w.WriteHeader(201)
		} else {
			w.Write(small)
		}
	}))
	defer git.Close()
	mux := http.NewServeMux()
	builds := developerBuildsWithStore(db, make(chan struct{}, 2), githubBuilds{api: git.URL, client: git.Client(), token: "fixture"})
	mux.Handle("POST /api/v1/developer/builds/{game}", builds)
	mux.Handle("GET /api/v1/developer/builds/{game}/{hash}", builds)
	mux.Handle("POST /api/v1/id/{op}", identity(db, nil))
	mux.Handle("POST /api/v1/developer/services/{game}", serviceSettings(db))
	mux.Handle("GET /id/", http.StripPrefix("/id/", http.FileServer(http.Dir("../web/dist"))))
	mux.HandleFunc("GET /developer/", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "../web/index.html") })
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.ReadTimeout = 90 * time.Second
	srv.Config.WriteTimeout = 120 * time.Second
	srv.StartTLS()
	defer srv.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "game.arc")
	wantHash := largeARCFixture(t, path, largeBuildLimit)

	const buildPath = "/api/v1/developer/builds/" + game
	call := func(method, path, token, content string, body io.Reader, length int64) *http.Response {
		t.Helper()
		r, err := http.NewRequest(method, srv.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", content)
		r.ContentLength = length
		if token != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		out, err := srv.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	respBody := func(resp *http.Response, status int) []byte {
		t.Helper()
		defer resp.Body.Close()
		b, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
		if err != nil || resp.StatusCode != status {
			t.Fatalf("got %d want %d: %s (%v)", resp.StatusCode, status, b, err)
		}
		return b
	}
	upload := func(file, token string, size int64, status int) []byte {
		t.Helper()
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		return respBody(call("POST", buildPath, token, "application/octet-stream", f, size), status)
	}
	upload(path, cookie, largeBuildLimit, 413) // feature is off by default
	t.Setenv("ARCLET_PRIVATE_LARGE_BUILDS", "1")
	upload(path, "", largeBuildLimit, 401)
	upload(path, guest, largeBuildLimit, 404)
	tooLarge := filepath.Join(dir, "one-byte-too-large.arc")
	if err := os.WriteFile(tooLarge, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(tooLarge, largeBuildLimit+1); err != nil {
		t.Fatal(err)
	}
	upload(tooLarge, cookie, largeBuildLimit+1, 413)

	if os.Getenv("CHROMIUM") != "" {
		browserCtx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		p := exec.CommandContext(browserCtx, "python3", "../tests/native_large_build_browser.py")
		pin := sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo)
		p.Env = append(os.Environ(), "ARCLET_TEST_URL="+srv.URL, "ARCLET_TEST_COOKIE="+cookie, "ARCLET_TEST_COOKIE_NAME="+cookieName,
			"ARCLET_TEST_ARC="+path, "ARCLET_TEST_TOO_LARGE="+tooLarge, "ARCLET_TEST_SHA512="+wantHash,
			"ARCLET_TEST_SPKI="+base64.StdEncoding.EncodeToString(pin[:]))
		p.Stdout = os.Stdout
		p.Stderr = os.Stderr
		if err := p.Run(); err != nil {
			t.Fatalf("real browser upload: %v", err)
		}

	} else {
		uploaded := upload(path, cookie, -1, 200) // verify chunked lengths without browser
		if !bytes.Contains(uploaded, []byte(wantHash)) {
			t.Fatal("wrong upload digest")
		}
	}
	var chunks, storedBytes int
	err := db.QueryRow(`SELECT count(*),sum(octet_length(data)) FROM developer_large_build_chunks WHERE project=$1 AND sha512=$2`, game, wantHash).Scan(&chunks, &storedBytes)
	if err != nil || chunks != 512 || storedBytes != largeBuildLimit {
		t.Fatalf("bad chunk metadata %d/%d (%v)", chunks, storedBytes, err)
	}
	var permit bool
	err = db.QueryRow(`SELECT test_permit IS NOT NULL FROM developer_builds WHERE project=$1 AND sha512=$2`, game, wantHash).Scan(&permit)
	if err != nil || permit {
		t.Fatalf("private archive got test permit: %v/%v", permit, err)
	}

	action := func(token, action string) *http.Response {
		b, _ := json.Marshal(map[string]string{"action": action, "game": game, "code": wantHash})
		return call("POST", "/api/v1/id/developer", token, "application/json", bytes.NewReader(b), int64(len(b)))
	}
	if got := respBody(action(cookie, "submit"), http.StatusServiceUnavailable); !bytes.Contains(got, []byte("large Store publishing is not enabled")) {
		t.Fatalf("Store submit did not fail at the default-off publication gate: %s", got)
	}
	respBody(action(cookie, "publishTestBuild"), 409)
	respBody(call("GET", buildPath+"/"+wantHash, guest, "", nil, 0), 404)
	t.Setenv("ARCLET_PRIVATE_LARGE_BUILDS", "0") // previously retained owner archive remains downloadable
	download := call("GET", buildPath+"/"+wantHash, cookie, "", nil, 0)
	h := sha512.New()
	n, err := io.Copy(h, download.Body)
	download.Body.Close()
	if err != nil || download.StatusCode != 200 || n != largeBuildLimit || download.ContentLength != n || hex.EncodeToString(h.Sum(nil)) != wantHash {
		t.Fatalf("download: %d %d %d %x (%v)", download.StatusCode, n, download.ContentLength, h.Sum(nil), err)
	}
	execSQL("UPDATE developer_large_build_chunks SET data=set_byte(data,0,9) WHERE project=$1 AND sha512=$2 AND part=511", game, wantHash)
	respBody(call("GET", buildPath+"/"+wantHash, cookie, "", nil, 0), 502)
	if got := respBody(call("POST", buildPath, cookie, "application/octet-stream", bytes.NewReader(small), int64(len(small))), 200); !bytes.Contains(got, []byte(fileHash)) {
		t.Fatal("ordinary upload lost its digest")
	}
	if got := respBody(call("GET", buildPath+"/"+fileHash, cookie, "", nil, 0), 200); !bytes.Equal(got, small) {
		t.Fatal("ordinary authenticated GitHub download changed")
	}
	t.Log("128 MiB exact SHA-512 round-trip and corruption gate; 128 MiB+1, legacy 100 MiB, Testers, Store review, other users and unsigned test dispatch all gated")
}
