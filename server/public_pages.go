package main

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
)

const publicSite = "https://arclet.ostapyrih.com"

// A real, indexable landing for each language. The Store and authenticated
// routes keep their React entry; game fragments are handled in the browser.
func publicPages(mux *http.ServeMux, webRoot string) {
	readPage := func(w http.ResponseWriter, path string) []byte {
		page, err := os.ReadFile(filepath.Join(webRoot, path))
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return nil
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		return page
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		path := "home/en.html"
		language := "en"
		if r.URL.Query().Get("lang") == "uk" {
			path, language = "home/uk.html", "uk"
		}
		if page := readPage(w, path); page != nil {
			w.Header().Set("Content-Language", language)
			if r.Method != http.MethodHead {
				w.Write(page)
			}
		}
	})
	mux.HandleFunc("GET /store/{$}", func(w http.ResponseWriter, r *http.Request) {
		if page := readPage(w, "index.html"); page != nil && r.Method != http.MethodHead {
			const storeHead = `<title>Arclet Store</title><link rel="canonical" href="` + publicSite + `/store/">`
			w.Write(bytes.Replace(page, []byte("<title>Arclet ID</title>"), []byte(storeHead), 1))
		}
	})
	mux.HandleFunc("GET /store", func(w http.ResponseWriter, r *http.Request) {
		target := "/store/"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		// With no fragment in Location, browsers retain the original one.
		http.Redirect(w, r, target, http.StatusPermanentRedirect)
	})
}
