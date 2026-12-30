package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type flashTestTransport func(*http.Request) (*http.Response, error)

func (f flashTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestFlashCatalogAndImage(t *testing.T) {
	data := "factory"
	sum := sha256.Sum256([]byte(data))
	digest := hex.EncodeToString(sum[:])
	imageURL := flashReleaseBase + "v1.2.3/factory-breadboard-mono.bin"
	bad := false
	client := &http.Client{Transport: flashTestTransport(func(r *http.Request) (*http.Response, error) {
		body := ""
		switch r.URL.String() {
		case flashReleaseAPI:
			body = `{"tag_name":"v1.2.3","assets":[{"name":"factory-breadboard-mono.bin","browser_download_url":"` + imageURL + `","size":7,"digest":"sha256:` + digest + `"},{"name":"factory-studio-s3.bin","browser_download_url":"` + flashReleaseBase + `v1.2.3/factory-studio-s3.bin","size":7,"digest":"sha256:` + digest + `"},{"name":"factory-devkit-color.bin","browser_download_url":"https://example.com/image.bin","size":7,"digest":"sha256:` + digest + `"}]}`
		case imageURL:
			body = data
			if bad {
				body = "corrupt"
			}
		default:
			t.Fatalf("unexpected upstream: %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	f := &flashReleases{api: flashReleaseAPI, client: client}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /flash/catalog", f.getCatalog)
	mux.HandleFunc("GET /flash/firmware/{version}/{board}", f.getImage)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	w := get("/flash/catalog")
	var catalog flashCatalog
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &catalog) != nil || len(catalog.Images) != 1 || catalog.Images[0].Board != "breadboard-mono" || catalog.Version != "v1.2.3" {
		t.Fatalf("unexpected catalog: %d %s", w.Code, w.Body.String())
	}
	w = get("/flash/firmware/v1.2.3/breadboard-mono")
	if w.Code != 200 || w.Body.String() != data {
		t.Fatalf("image: %d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{"/flash/firmware/v0.0.1/breadboard-mono", "/flash/firmware/v1.2.3/studio-s3", "/flash/firmware/v1.2.3/devkit-color"} {
		if w = get(path); w.Code != 404 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	bad = true
	if w = get("/flash/firmware/v1.2.3/breadboard-mono"); w.Code != 502 {
		t.Fatalf("corrupted image: %d", w.Code)
	}
}
