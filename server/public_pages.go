package main

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
)

const publicSite = "https://arclet.ostapyrih.com"

// Real, indexable home and Studio pages for each language. The Store and authenticated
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
	for route, prefix := range map[string]string{"GET /{$}": "home/", "GET /studio/{$}": "home/studio-"} {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			language := "en"
			if r.URL.Query().Get("lang") == "uk" {
				language = "uk"
			}
			if page := readPage(w, prefix+language+".html"); page != nil {
				w.Header().Set("Content-Language", language)
				if r.Method != http.MethodHead {
					w.Write(page)
				}
			}
		})
	}
	mux.Handle("GET /studio/download/{system}", &studioDownloads{api: studioReleasesAPI, client: &http.Client{}})
	mux.HandleFunc("GET /store/{$}", func(w http.ResponseWriter, r *http.Request) {
		if page := readPage(w, "index.html"); page != nil && r.Method != http.MethodHead {
			const storeHead = `<title>Arclet Store</title><link rel="canonical" href="` + publicSite + `/store/">`
			w.Write(bytes.Replace(page, []byte("<title>Arclet ID</title>"), []byte(storeHead), 1))
		}
	})
	mux.HandleFunc("GET "+storeFilesRoute+"{file...}", storeFilesHTTP(storeMirror))
	for _, path := range []string{"/store", "/studio"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			target := path + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			// With no fragment in Location, browsers retain the original one.
			http.Redirect(w, r, target, http.StatusPermanentRedirect)
		})
	}
}
