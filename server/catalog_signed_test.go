package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const nativeFixtureID = "native-128"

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
		"format": 1, "max_game_package_bytes": signedCatalogMaxBytes, "date": "2026-12-20", "revision": nativeFixtureRevision, "pages": 1, "total": 1,
	})
	main := map[string]any{"id": nativeFixtureID, "kind": "game", "name": map[string]string{"en": "Big Native Game"},
		"description": map[string]string{"en": "128 MiB verified Store listing"}, "version": "0.2.8", "genre": "puzzle", "size": signedCatalogMaxBytes}
	f.fixtureJSON(t, "v1/"+nativeFixtureRevision+"/pages/1.json", map[string]any{
		"format": 1, "revision": nativeFixtureRevision, "page": 1, "games": []any{main},
	})
	main["url"] = storeSite + "games/" + nativeFixtureID + "-0.2.8.arc"
	main["sha512"] = nativeFixtureServed
	main["build_sha512"] = nativeFixtureSource
	main["review_id"] = buildReview
	main["listing_review_id"] = listingReview
	main["downloads"] = map[string]any{"esp32s3": map[string]any{"url": main["url"], "size": signedCatalogMaxBytes, "sha512": nativeFixtureServed}}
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
	if w := send(on, detail, 200); !bytes.Contains(w.Body.Bytes(), []byte("134217728")) {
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
	for _, name := range []string{"good", "old signed index", "v2 format", "bad cert", "root signed no leaf", "missing index", "missing detail", "mixed revision",
		"wrong page count", "oversize variant", "different summary size", "system disguised as game", "untrusted package host", "invalid source digest"} {
		t.Run(name, func(t *testing.T) {
			f := newSignedCatalogFixture(t, 9, 0)
			edit := func(key, old, new string) {
				f.objects[key] = []byte(strings.Replace(string(f.objects[key]), old, new, 1))
			}
			switch name {
			case "old signed index":
				edit(signedCatalogIndexPath, `"max_game_package_bytes":134217728,`, "")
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
				edit(detail, `"size":134217728`, `"size":134217729`)
			case "different summary size":
				edit("v1/"+nativeFixtureRevision+"/pages/1.json", `"size":134217728`, `"size":134217727`)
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
			if name == "good" {
				if err != nil || len(games) != 1 || games[0].Size != signedCatalogMaxBytes || games[0].SHA512 != nativeFixtureServed ||
					games[0].BuildHash != nativeFixtureSource || games[0].Downloads["esp32s3"].SHA512 != nativeFixtureServed {
					t.Fatalf("%+v %v", games, err)
				}
			} else if err == nil || len(games) != 0 {
				t.Fatalf("unverified catalog exposed: %+v %v", games, err)
			}
		})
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
	found := false
	for _, g := range games {
		if g.Size == signedCatalogMaxBytes {
			found = true
		}
	}
	if !found {
		t.Fatal("publisher fixture did not contain exact 128 MiB entry")
	}
}
