package main

import (
	"errors"
	"net/http"
	"strings"
)

// webOrigins lets the website span several hosts: the pages of store., admin.,
// id. and developer.arcletos.com call the API on arcletos.com. The session cookie
// belongs to that host alone, so one sign-in covers every page. Other
// subdomains of the same site would also send that cookie, therefore the
// exact page origins are listed and every other origin is refused.
type webOrigins struct {
	api   string // main host; empty when each host is a site of its own
	pages map[string]bool
}

// website is set once in main, before requests are served.
var website webOrigins

func parseWebOrigins(api, pages string) (webOrigins, error) {
	if api == "" && pages == "" {
		return webOrigins{}, nil
	}
	host := parseDevOrigin("https://" + api)
	if host.url == "" || strings.ToLower(api) != api {
		return webOrigins{}, errors.New("ARCLET_API_HOST must be a lower-case host name")
	}
	site := webOrigins{api: host.host, pages: map[string]bool{}}
	for _, raw := range strings.Split(pages, ",") {
		page := parseDevOrigin(strings.TrimSpace(raw))
		if page.url == "" || strings.ToLower(page.url) != page.url || strings.Contains(page.host, "*") {
			return webOrigins{}, errors.New("ARCLET_WEB_ORIGINS must list https origins separated by commas")
		}
		site.pages[page.url] = true
	}
	return site, nil
}

// trusted reports a request made by one of the website's own pages.
func (s webOrigins) trusted(r *http.Request) bool {
	origin := r.Header.Values("Origin")
	return s.api != "" && r.Host == s.api && len(origin) == 1 && s.pages[origin[0]]
}

// allow answers CORS for the website's pages on the API host. Requests without
// an Origin (consoles, the CLI, images and downloads) and other hosts pass
// through unchanged.
func (s webOrigins) allow(next http.Handler) http.Handler {
	if s.api == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != s.api {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Origin")
		origin := r.Header.Values("Origin")
		if len(origin) == 0 || len(origin) == 1 && origin[0] == "https://"+s.api {
			next.ServeHTTP(w, r)
			return
		}
		if !s.trusted(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", origin[0])
		h.Set("Access-Control-Allow-Credentials", "true")
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			h.Set("Access-Control-Allow-Methods", "GET, POST, DELETE")
			h.Set("Access-Control-Allow-Headers", "Content-Type, Arclet-Console-Documents, Arclet-Console-Files")
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.Set("Access-Control-Expose-Headers", "X-Arclet-Store-Protocol")
		next.ServeHTTP(w, r)
	})
}
