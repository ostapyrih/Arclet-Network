package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const nativeFixtureID = "native-big"
const nativeFixtureBytes int64 = 160 << 20

var (
	nativeFixtureRevision = strings.Repeat("a", 64)
	nativeFixtureSource   = strings.Repeat("b", 128)
	nativeFixtureServed   = strings.Repeat("c", 128)
)

type signedCatalogFixture struct {
	root              ed25519.PublicKey
	issuer, publisher ed25519.PrivateKey
	cert              []byte
	objects           map[string][]byte
}

func (f signedCatalogFixture) fixtureJSON(t *testing.T, name string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	f.objects[name] = data
}

func newSignedCatalogFixture(t *testing.T, buildReview, listingReview int64) signedCatalogFixture {
	t.Helper()
	root, issuer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	storePub, publisher, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := make([]byte, 64)
	copy(cert, "ARCC")
	copy(cert[4:8], root)
	copy(cert[8:40], storePub)
	copy(cert[40:64], "store")
	cert = append(cert, ed25519.Sign(issuer, cert)...)
	f := signedCatalogFixture{root, issuer, publisher, cert, map[string][]byte{}}
	f.fixtureJSON(t, signedCatalogIndexPath, map[string]any{
		"format": 1, "schema": signedCatalogSchema, "date": "2026-12-20", "revision": nativeFixtureRevision, "pages": 1, "total": 1,
	})
	main := map[string]any{"id": nativeFixtureID, "kind": "game", "name": map[string]string{"en": "Big Native Game"},
		"description": map[string]string{"en": "160 MiB verified Store listing"}, "version": "0.2.8", "genre": "puzzle", "targets": map[string]any{"esp32s3": map[string]any{"size": nativeFixtureBytes}}}
	f.fixtureJSON(t, "v1/"+nativeFixtureRevision+"/pages/1.json", map[string]any{
		"format": 1, "revision": nativeFixtureRevision, "page": 1, "games": []any{main},
	})
	if buildReview == 0 {
		buildReview = 1
	}
	main["source_digest"] = nativeFixtureSource
	main["review_id"] = buildReview
	main["listing_review_id"] = listingReview
	main["targets"] = map[string]any{"esp32s3": map[string]any{"url": storeSite + "games/" + nativeFixtureID + "-0.2.8.esp32s3.arc",
		"size": nativeFixtureBytes, "sha512": nativeFixtureServed, "build_sha512": strings.Repeat("e", 128)}}
	f.fixtureJSON(t, "v1/"+nativeFixtureRevision+"/games/"+nativeFixtureID+".json", map[string]any{
		"format": 1, "revision": nativeFixtureRevision, "game": main,
	})
	return f
}

func (f signedCatalogFixture) certificate(body []byte) []byte {
	sig := append(bytes.Clone(f.cert), []byte("ARSG")...)
	sig = append(sig, f.publisher.Public().(ed25519.PublicKey)[:4]...)
	return append(sig, ed25519.Sign(f.publisher, body)...)
}

func (f signedCatalogFixture) get(_ context.Context, key string, limit int) ([]byte, error) {
	if !strings.HasPrefix(key, "v1/") {
		return nil, fmt.Errorf("unsafe fallback to %q", key)
	}
	base := strings.TrimSuffix(key, ".sig")
	body, ok := f.objects[base]
	if !ok {
		return nil, errStoreNotFound
	}
	if base != key {
		return f.certificate(body), nil
	}
	if len(body) > limit {
		return nil, errors.New("fixture exceeds byte limit")
	}
	return bytes.Clone(body), nil
}

func TestSignedCatalogInstallAdmission(t *testing.T) {
	f := newSignedCatalogFixture(t, 0, 0)
	version := 520
	wanted := request{Game: nativeFixtureID, Version: &version, CatalogRevision: nativeFixtureRevision}
	reader := signedCatalogReader{root: f.root, get: f.get}
	if err := reader.admitInstall(t.Context(), wanted); err != nil {
		t.Fatal(err)
	}
	for _, modify := range []func(*request){
		func(q *request) { q.Version = nil },
		func(q *request) { w := 521; q.Version = &w },
		func(q *request) { q.CatalogRevision = "" },
		func(q *request) { q.CatalogRevision = strings.Repeat("3", 64) },
	} {
		q := wanted
		modify(&q)
		if !errors.Is(reader.admitInstall(t.Context(), q), errCatalogEditionChanged) {
			t.Fatal("did not reject missing/stale edition or version")
		}
	}
	// Switch the upstream edition during the signed detail read. Its valid old
	// detail cannot authorize a command after the final live index changed.
	next := newSignedCatalogFixture(t, 0, 0)
	next.root, next.cert, next.publisher = f.root, f.cert, f.publisher
	next.objects[signedCatalogIndexPath] = bytes.ReplaceAll(f.objects[signedCatalogIndexPath], []byte(nativeFixtureRevision), []byte(strings.Repeat("d", 64)))
	var changed atomic.Bool
	reader.get = func(ctx context.Context, key string, limit int) ([]byte, error) {
		if strings.Contains(key, "/games/") {
			changed.Store(true)
		}
		if changed.Load() && strings.HasPrefix(key, signedCatalogIndexPath) {
			return next.get(ctx, key, limit)
		}
		return f.get(ctx, key, limit)
	}
	if !errors.Is(reader.admitInstall(t.Context(), wanted), errCatalogEditionChanged) {
		t.Fatal("accepted revision switch during admission")
	}
}

func TestSignedCatalogReadOnlyHTTP(t *testing.T) {
	f := newSignedCatalogFixture(t, 9, 0)
	var badHead atomic.Bool

	r := signedCatalogReader{root: f.root, get: func(ctx context.Context, key string, limit int) ([]byte, error) {
		if badHead.Load() && key == signedCatalogIndexPath+".sig" {
			return make([]byte, 200), nil
		}
		return f.get(ctx, key, limit)
	}}
	urlFor := signedCatalogRoute + "{document...}"
	handler := func() *http.ServeMux {
		mux := http.NewServeMux()
		mux.Handle("GET "+urlFor, signedCatalogHTTP(r))
		return mux
	}
	send := func(m *http.ServeMux, p string, code int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		m.ServeHTTP(w, httptest.NewRequest("GET", signedCatalogRoute+p, nil))
		if w.Code != code {
			t.Fatalf("%s got %d want %d: %s", p, w.Code, code, w.Body.String())
		}
		return w
	}
	on := handler()
	if w := send(on, "index.json", 200); w.Header().Get("X-Arclet-Store-Protocol") != "1" {
		t.Fatal("missing canonical source marker")
	}
	page := nativeFixtureRevision + "/pages/1.json"
	detail := nativeFixtureRevision + "/games/" + nativeFixtureID + ".json"
	send(on, page, 200)
	if w := send(on, detail, 200); !bytes.Contains(w.Body.Bytes(), []byte("167772160")) {
		t.Fatal("large signed size lost in browser API")
	}
	send(on, nativeFixtureRevision+"/system.json", 404)
	send(on, nativeFixtureRevision+"/games/"+nativeFixtureID+".arc", 404)
	send(on, strings.Repeat("d", 64)+"/pages/1.json", 409)
	badHead.Store(true)
	send(on, "index.json", 502)
	send(on, page, 502)
	send(on, detail, 502)
}

func TestSignedCatalogVerifiedSnapshotRejectsInconsistentAndUntrusted(t *testing.T) {
	detail := "v1/" + nativeFixtureRevision + "/games/" + nativeFixtureID + ".json"
	for _, name := range []string{"good", "signed bridge index", "old signed index", "wrong schema", "v2 format", "bad cert", "root signed no leaf", "missing index", "missing detail", "mixed revision",
		"wrong page count", "oversize variant", "overflow summary", "fractional summary", "negative summary", "different summary size", "system disguised as game", "untrusted package host", "invalid source digest"} {
		t.Run(name, func(t *testing.T) {
			f := newSignedCatalogFixture(t, 9, 0)
			edit := func(key, old, new string) {
				f.objects[key] = []byte(strings.Replace(string(f.objects[key]), old, new, 1))
			}
			switch name {
			case "signed bridge index":
				edit(signedCatalogIndexPath, `"schema":"arclet-store-v1"`, `"schema":"arclet-store-v1","max_game_package_bytes":134217728`)
			case "wrong schema":
				edit(signedCatalogIndexPath, `"schema":"arclet-store-v1"`, `"schema":"other","max_game_package_bytes":134217728`)
			case "old signed index":
				edit(signedCatalogIndexPath, `"schema":"arclet-store-v1"`, `"max_game_package_bytes":134217728`)
			case "v2 format":
				edit(signedCatalogIndexPath, `"format":1`, `"format":2`)
			case "missing index":
				delete(f.objects, signedCatalogIndexPath)
			case "missing detail":
				delete(f.objects, detail)
			case "mixed revision":
				edit(detail, nativeFixtureRevision, strings.Repeat("d", 64))
			case "wrong page count":
				edit(signedCatalogIndexPath, `"pages":1`, `"pages":2`)
			case "oversize variant":
				edit(detail, `"size":167772160`, `"size":4294967296`)
			case "overflow summary":
				edit("v1/"+nativeFixtureRevision+"/pages/1.json", `"size":167772160`, `"size":4294967296`)
			case "fractional summary":
				edit("v1/"+nativeFixtureRevision+"/pages/1.json", `"size":167772160`, `"size":167772160.5`)
			case "negative summary":
				edit("v1/"+nativeFixtureRevision+"/pages/1.json", `"size":167772160`, `"size":-1`)
			case "different summary size":
				edit("v1/"+nativeFixtureRevision+"/pages/1.json", `"size":167772160`, `"size":167772159`)
			case "system disguised as game":
				edit(detail, `"kind":"game"`, `"kind":"system"`)
			case "untrusted package host":
				edit(detail, storeSite, "https://wrong.example/")
			case "invalid source digest":
				edit(detail, nativeFixtureSource, "unknown")
			}
			r := signedCatalogReader{f.root, func(ctx context.Context, key string, limit int) ([]byte, error) {
				if !strings.HasPrefix(key, "v1/") {
					t.Error("attempted alternate catalog")
				}
				switch {
				case name == "bad cert" && key == detail+".sig":
					return bytes.Repeat([]byte{1}, 200), nil
				case name == "root signed no leaf" && key == detail+".sig":
					sig := append([]byte("ARSG"), f.root[:4]...)
					return append(sig, ed25519.Sign(f.issuer, f.objects[detail])...), nil
				default:
					return f.get(ctx, key, limit)
				}
			}}
			games, err := r.games(context.Background(), func(catalogSummary) bool { return true })
			if name == "good" || name == "signed bridge index" {
				if err != nil || len(games) != 1 || games[0].SourceDigest != nativeFixtureSource ||
					games[0].Targets["esp32s3"].Size != nativeFixtureBytes || games[0].Targets["esp32s3"].SHA512 != nativeFixtureServed {
					t.Fatalf("%+v %v", games, err)
				}
			} else if err == nil || len(games) != 0 {
				t.Fatalf("unverified catalog exposed: %+v %v", games, err)
			}
		})
	}
}

func TestSignedCatalogUint32MetadataBoundary(t *testing.T) {
	f := newSignedCatalogFixture(t, 0, 0)
	for k, b := range f.objects {
		f.objects[k] = bytes.ReplaceAll(b, []byte(`"size":167772160`), []byte(`"size":4294967295`))
	}
	r := signedCatalogReader{root: f.root, get: f.get}
	games, err := r.games(t.Context(), func(catalogSummary) bool { return true })
	if err != nil || len(games) != 1 || games[0].Targets["esp32s3"].Size != arcPackageMaxBytes {
		t.Fatalf("uint32 metadata: %+v %v", games, err)
	}
}

func TestSignedCatalogIndependentPublisherFixture(t *testing.T) {
	dir := os.Getenv("ARCLET_STORE_PUBLISHER_FIXTURE")
	if dir == "" {
		t.Skip("requires Store publisher's signed native fixture")
	}
	key, err := os.ReadFile(filepath.Join(dir, "root.pub"))
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(key))
	if len(fields) == 0 {
		t.Fatal("fixture Store root absent")
	}
	root, err := hex.DecodeString(fields[0])
	if err != nil {
		t.Fatal(err)
	}
	r := signedCatalogReader{root, func(ctx context.Context, p string, limit int) ([]byte, error) {
		if !strings.HasPrefix(p, "v1/") {
			t.Error("unexpected fallback")
		}
		file, err := os.Open(filepath.Join(dir, p))
		if err != nil {
			return nil, err
		}
		defer file.Close()
		return io.ReadAll(io.LimitReader(file, int64(limit)+1))
	}}
	games, err := r.games(context.Background(), func(catalogSummary) bool { return true })
	if err != nil || len(games) < 2 {
		t.Fatalf("%+v %v", games, err)
	}
	// The independent writer's two formerly oversized packages are checked
	// against their actual bytes as well as over the signed metadata path.
	expected := map[string]int64{"game-2": 134217732, "game-3": 134217729}
	for _, g := range games {
		n, large := expected[g.ID]
		if !large {
			continue
		}
		p := g.Targets["esp32s3"]
		path := filepath.Join(dir, p.path())
		f, e := os.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		sum := sha512.New()
		length, e := io.Copy(sum, io.LimitReader(f, n+1))
		f.Close()
		if e != nil || n != p.Size || n != length || hex.EncodeToString(sum.Sum(nil)) != p.SHA512 {
			t.Fatalf("published package %s: expected %d; signed %d; actual %d; error %v", g.ID, n, p.Size, length, e)
		}
		delete(expected, g.ID)
	}
	if len(expected) != 0 {
		t.Fatalf("missing formerly oversized writer games: %v", expected)
	}
	if os.Getenv("ARCLET_CATALOG_BROWSER") != "1" {
		return
	}
	mux := http.NewServeMux()
	mux.Handle("GET "+signedCatalogRoute+"{document...}", signedCatalogHTTP(r))
	mux.HandleFunc("GET /store/", func(w http.ResponseWriter, q *http.Request) { http.ServeFile(w, q, "../web/index.html") })
	mux.Handle("GET /id/", http.StripPrefix("/id/", http.FileServer(http.Dir("../web/dist"))))
	mux.HandleFunc("POST /api/v1/id/me", func(w http.ResponseWriter, q *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	site := httptest.NewServer(mux)
	defer site.Close()
	cmd := exec.Command("python3", "../tests/store_writer_sizes_browser.py")
	cmd.Env = append(os.Environ(), "ARCLET_TEST_CATALOG_URL="+site.URL)
	if output, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("writer-to-browser fixture: %v\n%s", e, output)
	} else {
		t.Logf("%s", output)
	}
}
