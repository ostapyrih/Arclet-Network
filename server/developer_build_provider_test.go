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
	"syscall"
	"testing"
	"time"
)

// Stand-in for a future storage provider. Its dynamic size capability is the
// only part that differs for the authenticated page/HTTP boundary under test.
type fixtureNativeBuildProvider struct {
	limit  int64
	file   string
	writes atomic.Int32
}

func (f *fixtureNativeBuildProvider) nativeUploadMaxBytes() int64 { return f.limit }
func (f *fixtureNativeBuildProvider) buildStorageReady() bool     { return true }
func (f *fixtureNativeBuildProvider) putNativeBuild(_ context.Context, game, hash string, blob []byte) error {
	f.writes.Add(1)
	return os.WriteFile(f.file, blob, 0600)
}
func (f *fixtureNativeBuildProvider) fetchNativeBuild(ctx context.Context, game, hash string, length int64) ([]byte, error) {
	body, err := os.Open(f.file)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return readBuild(body, length, length)
}

func TestNativeBuildUploadCapabilityBounds(t *testing.T) {
	if got := effectiveNativeUploadLimit(githubBuilds{}); got != 0 {
		t.Fatalf("unconfigured provider limit %d", got)
	}
	if got := effectiveNativeUploadLimit(githubBuilds{client: &http.Client{}}); got != 100<<20 {
		t.Fatalf("Github limit %d", got)
	}
	if got := effectiveNativeUploadLimit(&fixtureNativeBuildProvider{limit: 256 << 20}); got != 256<<20 {
		t.Fatalf("provider above former ceiling %d", got)
	}
	if got := effectiveNativeUploadLimit(&fixtureNativeBuildProvider{limit: 1 << 40}); got != arcPackageMaxBytes {
		t.Fatalf("format bound %d", got)
	}
	if got := effectiveNativeUploadLimit(&fixtureNativeBuildProvider{limit: -1}); got != 0 {
		t.Fatalf("negative provider size %d", got)
	}
}

func TestDeveloperBuildUploadProviderHTTP(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_BUILD_CAPABILITY") != "1" {
		t.Skip("requires disposable local PostgreSQL; Chromium is optional")
	}
	t.Setenv("ARCLET_PRIVATE_LARGE_BUILDS", "1") // obsolete opt-in must have no effect
	t.Setenv("ARCLET_TEST_SIGNING_SEED", strings.Repeat("26", 32))
	db := isolatedLoopbackBuildDB(t)
	username, cookie, cli := "ProviderFixture", secret(32), secret(32)
	const game = "test-game"
	var account int64
	if err := db.QueryRow(`INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id`, username).Scan(&account); err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '1 hour')`, []any{digest(cookie), account}},
		{`INSERT INTO developer_cli_tokens(digest,account_id) VALUES($1,$2)`, []any{digest(cli), account}},
		{`INSERT INTO developer_projects(game,owner_id,title,genre,assets) VALUES($1,$2,'Big resources','puzzle','{"screen1":"one","screen2":"two"}')`, []any{game, account}},
	} {
		if _, err := db.Exec(q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []struct {
		name  string
		limit int64
	}{{"github-contents", 100 << 20}, {"future-provider", 160 << 20}} {
		t.Run(mode.name, func(t *testing.T) {
			dir := t.TempDir()
			storage := &fixtureNativeBuildProvider{limit: mode.limit, file: filepath.Join(dir, "stored.arc")}
			var provider nativeBuildStorage = storage
			if mode.name == "github-contents" {
				// Stream the existing Contents JSON/Base64 wire into a fixture file
				// without holding a second 100 MiB package or JSON blob in memory.
				github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") != "Bearer fixture" {
						http.Error(w, "fixture authorization", 403)
						return
					}
					if r.Method == http.MethodGet && r.URL.Path == "/" {
						io.WriteString(w, `{"private":true}`)
						return
					}
					if !strings.HasPrefix(r.URL.Path, "/contents/builds/"+game+"/") {
						t.Error("unexpected Contents path")
						http.NotFound(w, r)
						return
					}
					if r.Method == http.MethodGet {
						http.ServeFile(w, r, storage.file)
						return
					}
					if r.Method != http.MethodPut {
						http.Error(w, "unexpected", 400)
						return
					}
					const prefix = `{"message":"Store private Arclet build","content":"`
					const suffix = `"}`
					got := make([]byte, len(prefix))
					_, err := io.ReadFull(r.Body, got)
					if err != nil || string(got) != prefix {
						t.Errorf("wrong Contents encoding: %v", err)
						http.Error(w, "invalid", 400)
						return
					}
					file, err := os.Create(storage.file)
					if err != nil {
						t.Error(err)
						http.Error(w, "fixture I/O", 500)
						return
					}
					n, err := io.Copy(file, base64.NewDecoder(base64.StdEncoding, io.LimitReader(r.Body, r.ContentLength-int64(len(prefix)+len(suffix)))))
					closeErr := file.Close()
					tail := make([]byte, len(suffix))
					_, suffixErr := io.ReadFull(r.Body, tail)
					if n != mode.limit || err != nil || closeErr != nil || suffixErr != nil || string(tail) != suffix {
						t.Errorf("wrong Contents body length %d (%v/%v/%v)", n, err, closeErr, suffixErr)
						http.Error(w, "bad body", 400)
						return
					}
					storage.writes.Add(1)
					w.WriteHeader(201)
				}))
				defer github.Close()
				provider = githubBuilds{api: github.URL, token: "fixture", client: github.Client()}
			}
			build := developerBuildsWithStore(db, make(chan struct{}, 1), provider)
			mux := http.NewServeMux()
			mux.Handle("POST /api/v1/id/{op}", identityWithBuildStorage(db, nil, nil, provider))
			mux.Handle("POST /api/v1/developer/builds/{game}", build)
			mux.Handle("GET /api/v1/developer/builds/{game}/{hash}", build)
			mux.Handle("POST /api/v1/developer/services/{game}", serviceSettings(db))
			mux.Handle("GET /id/", http.StripPrefix("/id/", http.FileServer(http.Dir("../web/dist"))))
			mux.HandleFunc("GET /developer/", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "../web/index.html") })
			srv := httptest.NewTLSServer(mux)
			defer srv.Close()
			send := func(route, auth, content string, body io.Reader, length int64, status int) []byte {
				t.Helper()
				r, err := http.NewRequest("POST", srv.URL+route, body)
				if err != nil {
					t.Fatal(err)
				}
				if auth == "cli" {
					r.Header.Set("Authorization", "Bearer "+cli)
				} else if auth == "owner" {
					r.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
				}
				r.Header.Set("Content-Type", content)
				r.ContentLength = length
				res, err := srv.Client().Do(r)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				raw, err := io.ReadAll(io.LimitReader(res.Body, 65536))
				if err != nil || res.StatusCode != status {
					t.Fatalf("%s got %d want %d: %s (%v)", route, res.StatusCode, status, raw, err)
				}
				if status == 413 && res.Header.Get("X-Arclet-Native-Upload-Bytes") != strconv.FormatInt(mode.limit, 10) {
					t.Fatalf("upload byte cap header does not match provider: %v", res.Header)
				}
				return raw
			}
			detail := []byte(`{"action":"get","game":"test-game"}`)
			getProject := func() map[string]any {
				raw := send("/api/v1/id/developer", "owner", "application/json", bytes.NewReader(detail), int64(len(detail)), 200)
				var result struct{ Developer map[string]any }
				if err := json.Unmarshal(raw, &result); err != nil {
					t.Fatal(err)
				}
				return result.Developer
			}
			if d := getProject(); d["native_upload_bytes"] != float64(mode.limit) {
				t.Fatalf("wrong measured provider limit: %v", d["native_upload_bytes"])
			}
			pkg := filepath.Join(dir, "game.arc")
			expected := nativeUploadBoundaryFixture(t, pkg, mode.limit)
			oversized := filepath.Join(dir, "oversize.arc")
			if err := os.WriteFile(oversized, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(oversized, mode.limit+1); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(oversized)
			if err != nil {
				t.Fatal(err)
			}
			const path = "/api/v1/developer/builds/" + game
			// The bearer-token CLI is bounded by the same provider as the browser.
			send(path, "cli", "application/octet-stream", f, mode.limit+1, 413)
			f.Close()
			if storage.writes.Load() != 0 {
				t.Fatal("oversize reached storage")
			}
			if os.Getenv("CHROMIUM") != "" {
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
				defer cancel()
				pin := sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo)
				p := exec.CommandContext(ctx, "python3", "../tests/native_large_build_browser.py")
				p.Env = append(os.Environ(), "ARCLET_TEST_URL="+srv.URL, "ARCLET_TEST_COOKIE="+cookie, "ARCLET_TEST_COOKIE_NAME="+cookieName,
					"ARCLET_TEST_ARC="+pkg, "ARCLET_TEST_TOO_LARGE="+oversized, "ARCLET_TEST_SHA512="+expected, "ARCLET_TEST_LIMIT_MIB="+strconv.FormatInt(mode.limit>>20, 10),
					"ARCLET_TEST_SPKI="+base64.StdEncoding.EncodeToString(pin[:]))
				if out, err := p.CombinedOutput(); err != nil {
					t.Fatalf("browser upload: %v\n%s", err, out)
				} else {
					t.Log(string(out))
				}
			} else {
				body, err := os.Open(pkg)
				if err != nil {
					t.Fatal(err)
				}
				defer body.Close()
				raw := send(path, "cli", "application/octet-stream", body, -1, 200)
				if !bytes.Contains(raw, []byte(expected)) {
					t.Fatalf("wrong digest %s", raw)
				}
			}
			var historicalTable bool
			if err := db.QueryRow(`SELECT to_regclass('developer_large_build_chunks') IS NOT NULL`).Scan(&historicalTable); err != nil {
				t.Fatal(err)
			}
			if historicalTable {
				var history int
				if err := db.QueryRow(`SELECT count(*) FROM developer_large_build_chunks`).Scan(&history); err != nil || history != 0 {
					t.Fatalf("upload wrote DB payload: %d %v", history, err)
				}
			}
			if storage.writes.Load() != 1 {
				t.Fatalf("expected one provider write, got %d", storage.writes.Load())
			}
		})
	}
}

func nativeUploadBoundaryFixture(t *testing.T, path string, size int64) (nameHash string) {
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
		256 << 10:   []byte("first resource sentinel"),
		size - 4096: []byte("last resource sentinel"),
	} {
		if _, err := f.WriteAt(data, at); err != nil {
			t.Fatal(err)
		}
	}
	read, err := syscall.Mmap(int(f.Fd()), 0, int(size), syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Munmap(read)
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
