package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStudioDownload(t *testing.T) {
	at := studioReleases + "/download/"
	calls, status := 0, http.StatusOK
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(status)
		w.Write([]byte(`[
 {"tag_name":"v0.3.0","assets":[{"browser_download_url":"` + at + `v0.3.0/core.exe"}]},
 {"tag_name":"desktop-v0.4.0","draft":true,"assets":[{"browser_download_url":"` + at + `desktop-v0.4.0/a.exe"}]},
 {"tag_name":"desktop-v0.3.0","assets":[{"browser_download_url":"https://example.com/a.exe"},{"browser_download_url":"` + at + `desktop-v0.3.0/new.exe"},{"browser_download_url":"` + at + `desktop-v0.3.0/new-arm64.dmg"}]},
 {"tag_name":"desktop-v0.2.0","assets":[{"browser_download_url":"` + at + `desktop-v0.2.0/old.exe"},{"browser_download_url":"` + at + `desktop-v0.2.0/old.deb"},{"browser_download_url":"` + at + `desktop-v0.2.0/old-x64.dmg"},{"browser_download_url":"` + at + `desktop-v0.2.0/old-arm64.dmg"}]}]`))
	}))
	defer api.Close()
	downloads := &studioDownloads{api: api.URL, client: api.Client()}
	mux := http.NewServeMux()
	mux.Handle("GET /studio/download/{system}", downloads)
	get := func(system string, code int, location string) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/studio/download/"+system, nil))
		if rec.Code != code || rec.Header().Get("Location") != location {
			t.Fatalf("%s: %d %q", system, rec.Code, rec.Header().Get("Location"))
		}
	}
	status = http.StatusBadGateway
	get("windows", 302, studioReleases)
	status, downloads.next = http.StatusOK, time.Time{}
	get("windows", 302, at+"desktop-v0.3.0/new.exe")
	get("linux", 302, at+"desktop-v0.2.0/old.deb")
	get("macos-arm64", 302, at+"desktop-v0.3.0/new-arm64.dmg")
	get("macos-x64", 302, at+"desktop-v0.2.0/old-x64.dmg")
	get("plan9", 404, "")
	if calls != 2 {
		t.Fatalf("the list was read %d times", calls)
	}
	status, downloads.next = http.StatusBadGateway, time.Time{}
	get("windows", 302, at+"desktop-v0.3.0/new.exe")
}
