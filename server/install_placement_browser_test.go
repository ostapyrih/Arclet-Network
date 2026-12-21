package main

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Real Store/Console shells and identity endpoints against a disposable DB.
// Only the public catalog origin is stubbed by the browser.
func TestInstallPlacementBrowser(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_INSTALL_BROWSER") != "1" {
		t.Skip("requires local PostgreSQL, Chromium, and a built website")
	}
	db := isolatedLoopbackBuildDB(t)
	web := os.Getenv("ARCLET_INSTALL_BROWSER_WEB")
	if web == "" {
		web = "../web/dist"
	}
	web, err := filepath.Abs(web)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(web, "index.html")); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identityWithCatalog(db, nil, dispatchStore, activeNativeBuildStorage(), placementFixtureAdmission))
	publicPages(mux, web)
	mux.Handle("GET /id/", http.StripPrefix("/id/", http.FileServer(http.Dir(web))))
	site := httptest.NewTLSServer(mux)
	defer site.Close()
	cert := sha256.Sum256(site.Certificate().RawSubjectPublicKeyInfo)
	test := exec.CommandContext(t.Context(), "python3", "../tests/install_placement_browser.py")
	test.Env = append(os.Environ(), "ARCLET_INSTALL_TEST_URL="+site.URL,
		"ARCLET_INSTALL_TEST_SPKI="+base64.StdEncoding.EncodeToString(cert[:]))
	if output, e := test.CombinedOutput(); e != nil {
		t.Fatalf("install user paths: %v\n%s", e, output)
	} else {
		t.Log(string(output))
	}
}
