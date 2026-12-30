package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublicStoreRoutes(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(`<!doctype html><html><head><title>Arclet ID</title></head><body></body></html>`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "home"), 0700); err != nil {
		t.Fatal(err)
	}
	for locale, suffix := range map[string]string{"en": "", "uk": "?lang=uk"} {
		doc := `<!doctype html><html lang="` + locale + `"><head><title>Arclet</title><link rel="canonical" href="` + publicSite + "/" + suffix +
			`"></head><body><main><h1>Arclet</h1><a href="/store/">Store</a></main></body></html>`
		if err := os.WriteFile(filepath.Join(dir, "home", locale+".html"), []byte(doc), 0600); err != nil {
			t.Fatal(err)
		}
		doc = strings.ReplaceAll(strings.Replace(doc, publicSite+"/", publicSite+"/studio/", 1), "<title>Arclet<", "<title>Arclet Studio<")
		if err := os.WriteFile(filepath.Join(dir, "home", "studio-"+locale+".html"), []byte(doc), 0600); err != nil {
			t.Fatal(err)
		}
		doc = strings.ReplaceAll(strings.Replace(doc, publicSite+"/studio/", publicSite+"/flash/", 1), "<title>Arclet Studio<", "<title>Install Arclet OS<")
		if err := os.WriteFile(filepath.Join(dir, "home", "flash-"+locale+".html"), []byte(doc), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	publicPages(mux, dir)
	for _, test := range []struct {
		path, canonical, title, language string
	}{
		{"/", "/", "Arclet", "en"},
		{"/?game=microcity", "/", "Arclet", "en"},
		{"/?lang=uk", "/?lang=uk", "Arclet", "uk"},
		{"/?lang=unknown", "/", "Arclet", "en"},
		{"/studio/", "/studio/", "Arclet Studio", "en"},
		{"/studio/?lang=uk", "/studio/?lang=uk", "Arclet Studio", "uk"},
		{"/flash/", "/flash/", "Install Arclet OS", "en"},
		{"/flash/?lang=uk", "/flash/?lang=uk", "Install Arclet OS", "uk"},
		{"/store/", "store", "Arclet Store", ""},
		{"/store/?source=docs", "store", "Arclet Store", ""},
	} {
		canonical := publicSite + test.canonical
		if test.canonical == "store" {
			canonical = "https://store.arcletos.com/"
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, test.path, nil))
		if body := rec.Body.String(); rec.Code != 200 ||
			!strings.Contains(body, `<link rel="canonical" href="`+canonical+`">`) ||
			!strings.Contains(body, "<title>"+test.title+"</title>") ||
			strings.Contains(body, "noindex") || rec.Header().Get("X-Robots-Tag") != "" ||
			rec.Header().Get("Content-Language") != test.language {
			t.Fatalf("%s: wrong canonical, language or indexing: %d / %s", test.path, rec.Code, body)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, "/store?source=docs", nil))
		if rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != "/store/?source=docs" {
			t.Fatalf("%s redirect: %d got %q", method, rec.Code, rec.Header().Get("Location"))
		}
	}
	for _, expected := range []struct {
		method, path string
		code         int
	}{
		{http.MethodHead, "/store/", 200},
		{http.MethodHead, "/?lang=uk", 200},
		{http.MethodHead, "/studio/", 200},
		{http.MethodGet, "/studio", 308},
		{http.MethodGet, "/flash", 308},
		{http.MethodHead, "/flash/", 200},
		{http.MethodGet, "/studio/unrelated", 404},
		{http.MethodGet, "/store/unrelated", 404},
		{http.MethodPost, "/store/", 405},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(expected.method, expected.path, nil))
		if rec.Code != expected.code {
			t.Fatalf("%s %s: %d", expected.method, expected.path, rec.Code)
		}
		if expected.method == http.MethodHead {
			if data, _ := io.ReadAll(rec.Result().Body); len(data) > 0 {
				t.Fatal("HEAD returned a body")
			}
		}
	}
}
