package main

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestParseWebOrigins(t *testing.T) {
	if s, e := parseWebOrigins("", ""); e != nil || s.api != "" {
		t.Fatal("the website is optional")
	}
	for _, tc := range [][2]string{
		{"", "https://site.example"}, {"site.example", ""}, {"https://site.example", "https://site.example"},
		{"site.example/x", "https://site.example"}, {"API.site.example", "https://site.example"},
		{"site.example", "http://site.example"}, {"site.example", "https://site.example/"},
		{"site.example", "https://*.site.example"}, {"site.example", "https://site.example,"},
	} {
		if _, e := parseWebOrigins(tc[0], tc[1]); e == nil {
			t.Errorf("accepted %q", tc)
		}
	}
}

func TestWebsiteOrigins(t *testing.T) {
	site, err := parseWebOrigins("site.example", "https://site.example, https://admin.site.example")
	if err != nil {
		t.Fatal(err)
	}
	const page, old = "https://admin.site.example", "https://old.example"
	for _, tc := range []struct {
		name, host, method, origin string
		want                       int
		allowed                    bool
	}{
		{"page", "site.example", "POST", page, 200, true},
		{"preflight", "site.example", "OPTIONS", page, 204, true},
		{"unlisted subdomain", "site.example", "POST", "https://evil.site.example", 403, false},
		{"unlisted preflight", "site.example", "OPTIONS", "https://evil.site.example", 403, false},
		{"plain http page", "site.example", "POST", "http://admin.site.example", 403, false},
		{"opaque", "site.example", "POST", "null", 403, false},
		{"console", "site.example", "POST", "", 200, false},
		{"own page", "site.example", "POST", "https://site.example", 200, false},
		{"old host", "old.example", "POST", old, 200, false},
		{"page on the old host", "old.example", "POST", page, 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "https://"+tc.host+"/api/v1/id/me", nil)
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if tc.method == "OPTIONS" {
				r.Header.Set("Access-Control-Request-Method", "POST")
			}
			w := httptest.NewRecorder()
			site.allow(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})).ServeHTTP(w, r)
			got := w.Header().Get("Access-Control-Allow-Origin")
			if w.Code != tc.want || (got != "") != tc.allowed || tc.allowed && got != tc.origin {
				t.Fatalf("status %d, allowed origin %q", w.Code, got)
			}
		})
	}
}

func TestWebsitePagesPassOriginChecks(t *testing.T) {
	previous := website
	t.Cleanup(func() { website = previous })
	website, _ = parseWebOrigins("site.example", "https://admin.site.example")
	cfg := gameCloudConfig{host: "old.example", proxy: netip.MustParseAddr("127.0.0.1"), proxyKey: strings.Repeat("a", 64)}
	for _, tc := range []struct {
		host, origin, fetchSite string
		transport, account, own bool
	}{
		{"site.example", "https://admin.site.example", "same-site", true, true, true},
		{"site.example", "https://admin.site.example", "cross-site", true, false, true},
		{"site.example", "https://evil.site.example", "same-site", true, false, false},
		{"site.example", "https://old.example", "cross-site", true, false, false},
		{"old.example", "https://old.example", "same-origin", true, true, true},
		{"old.example", "https://admin.site.example", "cross-site", true, false, false},
		{"other.example", "https://other.example", "same-origin", false, true, false},
	} {
		r := httptest.NewRequest("POST", "http://"+tc.host+"/api/v1/developer/cloud-data/game", nil)
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set(gameCloudInlet, cfg.proxyKey)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Sec-Fetch-Site", tc.fetchSite)
		if cfg.transport(r) != tc.transport || sameOriginAccountJSON(r) != tc.account || cfg.ownPage(r) != tc.own {
			t.Errorf("%+v: transport %t, account %t, own page %t", tc, cfg.transport(r), sameOriginAccountJSON(r), cfg.ownPage(r))
		}
	}
}
