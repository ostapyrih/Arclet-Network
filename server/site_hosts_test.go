package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSectionsHaveTheirOwnHosts(t *testing.T) {
	site, err := parseWebOrigins("site.example", "https://site.example,https://store.site.example")
	if err != nil {
		t.Fatal(err)
	}
	h := site.sections(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Served", r.URL.Path) }))
	for _, tc := range []struct{ host, target, served, location string }{
		{"site.example", "/", "/", ""},
		{"site.example", "/studio/?lang=uk", "/studio/", ""},
		{"site.example", "/store/?a=1", "", "https://store.site.example/?a=1"},
		{"site.example", "/id/", "", "https://id.site.example/"},
		{"site.example", "/id/account/?tab=cli", "", "https://id.site.example/account/?tab=cli"},
		{"site.example", "/profile/", "", "https://id.site.example/profile/"},
		{"site.example", "/admin/team/", "", "https://admin.site.example/team/"},
		{"site.example", "/developer/games/x/?view=builds", "", "https://developer.site.example/games/x/?view=builds"},
		{"site.example", "/developer", "", "https://developer.site.example/"},
		{"site.example", "/developer//evil.example/", "", "https://developer.site.example//evil.example/"},
		{"site.example", "/api/v1/status", "/api/v1/status", ""},
		{"site.example", "/id/app.js", "/id/app.js", ""},
		{"site.example", "/store/files/x", "/store/files/x", ""},
		{"site.example", "/studio/download/linux", "/studio/download/linux", ""},
		{"store.site.example", "/", "/store/", ""},
		{"store.site.example", "/id/app.js", "/id/app.js", ""},
		{"store.site.example", "/api/v1/status", "/api/v1/status", ""},
		{"store.site.example", "/store/", "", "https://store.site.example/"},
		{"store.site.example", "/admin/", "", "https://admin.site.example/"},
		{"store.site.example", "/studio/", "", "https://site.example/studio/"},
		{"admin.site.example", "/", "/admin/", ""},
		{"admin.site.example", "/servers/", "/admin/servers/", ""},
		{"developer.site.example", "/games/x/", "/developer/games/x/", ""},
		{"id.site.example", "/", "/id/", ""},
		{"id.site.example", "/account/", "/id/account/", ""},
		{"id.site.example", "/social/", "/social/", ""},
		{"evil.site.example", "/store/", "/store/", ""},
		{"old.example", "/store/", "/store/", ""},
		{"old.example", "/admin/team/", "/admin/team/", ""},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "https://"+tc.host+tc.target, nil))
		if w.Header().Get("Served") != tc.served || w.Header().Get("Location") != tc.location {
			t.Errorf("%s%s: served %q, sent to %q", tc.host, tc.target, w.Header().Get("Served"), w.Header().Get("Location"))
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "https://site.example/id/", nil))
	if w.Code != 200 {
		t.Fatal("only page loads are sent elsewhere")
	}
}
