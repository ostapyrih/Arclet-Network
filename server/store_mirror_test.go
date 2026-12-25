package main

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestStoreMirror(t *testing.T) {
	f := newSignedCatalogFixture(t, 0, 0)
	body := []byte("package")
	sum := sha512.Sum512(body)
	detail := "v1/" + nativeFixtureRevision + "/games/" + nativeFixtureID + ".json"
	f.objects[detail] = bytes.Replace(f.objects[detail], []byte(nativeFixtureServed), []byte(hex.EncodeToString(sum[:])), 1)
	f.fixtureJSON(t, "v1/"+nativeFixtureRevision+"/system.json", map[string]any{"format": 1, "revision": nativeFixtureRevision,
		"games": []any{map[string]any{"id": "store", "cover": storeSite + "games/store/cover.png"}}})
	const pkg, cover = "games/" + nativeFixtureID + "-0.2.8.esp32s3.arc", "games/store/cover.png"
	files := map[string]string{pkg: "damaged", cover: "picture"}
	open := func(_ context.Context, name string) (io.ReadCloser, error) {
		data, ok := files[name]
		if !ok {
			return nil, errStoreNotFound
		}
		return io.NopCloser(strings.NewReader(data)), nil
	}
	m, err := openStoreMirror(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	remote := signedCatalogReader{root: f.root, get: f.get}
	if err = m.update(t.Context(), remote, open); !errors.Is(err, errInvalidCatalog) {
		t.Fatal("accepted a damaged package: ", err)
	}
	if _, ready, _ := m.read(signedCatalogIndexPath, catalogIndexBytes); ready {
		t.Fatal("an incomplete copy is visible")
	}
	files[pkg] = string(body)
	if err = m.update(t.Context(), remote, open); err != nil {
		t.Fatal(err)
	}
	local := signedCatalogReader{root: f.root, get: func(_ context.Context, name string, limit int) ([]byte, error) {
		data, _, err := m.read(name, limit)
		return data, err
	}}
	if games, err := local.games(t.Context(), func(catalogSummary) bool { return true }); err != nil || len(games) != 1 {
		t.Fatal(games, err)
	}
	// An unchanged catalog downloads nothing.
	if err = m.update(t.Context(), remote, func(context.Context, string) (io.ReadCloser, error) { return nil, errors.New("downloaded") }); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(m.file("games/.new-1"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+storeFilesRoute+"{file...}", storeFilesHTTP(m))
	for name, want := range map[string]string{pkg: string(body), cover: "picture", "games/new.png": "", "games/.new-1": "", "games/../v1/index.json": ""} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", storeFilesRoute+name, nil))
		if (w.Code == 200) != (want != "") || want != "" && w.Body.String() != want {
			t.Errorf("%s: %d %q", name, w.Code, w.Body)
		}
	}
}

func TestStoreMirrorPaths(t *testing.T) {
	for _, name := range []string{"../x", "games/../../x", "/etc/passwd", "games//x", ".hidden", `games\x`, "games/x?y", ""} {
		if storeFilePath.MatchString(name) {
			t.Errorf("accepted %q", name)
		}
		if err := storeAssets(storeSite+name, map[string]string{}); err == nil {
			t.Errorf("collected %q", name)
		}
	}
}
