package main

import (
	"net/http"
	"net/url"
	"strings"
)

// siteSections are the parts of the website with a host of their own. Page code
// and handlers name a page by its long path, /developer/games/x/; on
// developer.arcletos.com its address is /games/x/. web/site-hosts.ts has the
// same table.
var siteSections = []string{"store", "admin", "id", "developer"}

// sectionPage says where the page of a long path lives: the section's host name
// (empty for the main host) and the short path there. Anything that is not a
// page of the site, such as the API, assets and downloads, has none.
func sectionPage(path string) (section, short string, page bool) {
	switch path {
	case "/profile", "/social":
		return "id", path + "/", true
	case "/profile/", "/social/":
		return "id", path, true
	case "/studio", "/studio/":
		return "", "/studio/", true
	case "/flash", "/flash/":
		return "", "/flash/", true
	case "/id", "/id/":
		return "id", "/", true
	case "/id/account", "/id/account/":
		return "id", "/account/", true
	case "/store", "/store/":
		return "store", "/", true
	}
	for _, name := range []string{"admin", "developer"} {
		if rest, ok := strings.CutPrefix(path, "/"+name); ok && (rest == "" || rest[0] == '/') {
			return name, "/" + strings.TrimPrefix(rest, "/"), true
		}
	}
	return "", "", false
}

// sections gives every section of the website its host. Requests to other hosts,
// such as the one of older consoles, pass through unchanged.
func (s webOrigins) sections(next http.Handler) http.Handler {
	if s.api == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		here := ""
		for _, name := range siteSections {
			if r.Host == name+"."+s.api {
				here = name
			}
		}
		if here == "" && r.Host != s.api || r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		path := r.URL.Path
		if section, short, page := sectionPage(path); page {
			if section == here && short == path {
				next.ServeHTTP(w, r)
				return
			}
			to := url.URL{Scheme: "https", Host: strings.TrimPrefix(section+".", ".") + s.api, Path: short, RawQuery: r.URL.RawQuery}
			// Browsers keep the fragment. Not permanent: a cached redirect
			// could not be taken back.
			http.Redirect(w, r, to.String(), http.StatusFound)
			return
		}
		if here == "" || strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/id/") || strings.HasPrefix(path, storeFilesRoute) {
			next.ServeHTTP(w, r)
			return
		}
		inside := r.Clone(r.Context())
		inside.URL.Path, inside.URL.RawPath = "/"+here+path, ""
		next.ServeHTTP(w, inside)
	})
}
