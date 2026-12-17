package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Use the same signed and projected Testers build as the player round-trip.
// The owner's pre-existing identity is local to this disposable Dev DB.
func verifyCloudOwnerPlane(t *testing.T, db *sql.DB, scope request, actor int64) func() {
	t.Helper()
	owner, other := secret(32), secret(32)
	if _, e := db.Exec(`INSERT INTO sessions(digest,account_id,expires) VALUES($1,1,now()+interval '1 hour'),($2,$3,now()+interval '1 hour')`, digest(owner), digest(other), actor); e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identity(db, &hub{db: db}))
	call := func(cookie string, in cloudConsoleAction, want int) []byte {
		t.Helper()
		raw, e := json.Marshal(in)
		if e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest("POST", "https://dev.local/api/v1/id/cloud-data-console", bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://dev.local")
		if cookie == "game" {
			r.Header.Set("Authorization", "Bearer fixture")
			cookie = owner
		}
		if cookie == "cross" {
			r.Header.Set("Origin", "https://other.local")
			cookie = owner
		}
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("owner %s: got %d expected %d: %s", in.Action, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	status := cloudConsoleAction{Game: scope.Game, Action: "status"}
	create := cloudConsoleAction{Game: scope.Game, Action: "create", Name: "inventory"}
	enable := cloudConsoleAction{Game: scope.Game, Action: "enable", Version: scope.Version, Digest: scope.ServiceBuild}
	t.Setenv("ARCLET_DEV_RUNTIME_AUTHORITY", "lab")
	call(owner, status, 404)
	t.Setenv("ARCLET_DEV_RUNTIME_AUTHORITY", "bridge")
	call("", status, 401)
	call("cross", create, 403)
	call("game", create, 403)
	call(other, status, 403)
	call(other, enable, 403)
	call(other, create, 403)
	t.Setenv("ARCLET_ENV", "production")
	call(owner, create, 404)
	t.Setenv("ARCLET_ENV", "development")
	t.Setenv(devCloudFlag, "0")
	call(owner, enable, 404)
	t.Setenv(devCloudFlag, "1")
	invalid := create
	invalid.Name = "bad name"
	call(owner, invalid, 400)
	mismatch := enable
	mismatch.Digest = strings.Repeat("3", 128)
	call(owner, mismatch, 409)
	bridge := func(enabled bool) {
		t.Helper()
		if _, e := db.Exec("UPDATE development_bridge_projects SET enabled=$2 WHERE game=$1", scope.Game, enabled); e != nil {
			t.Fatal(e)
		}
	}
	bridge(false)
	call(owner, create, 403)
	call(owner, enable, 403)
	bridge(true)
	call(owner, create, 200)
	call(owner, create, 409)
	response := call(owner, enable, 200)
	if !bytes.Contains(response, []byte(`"enabled":true`)) {
		t.Fatal("missing verified build grant")
	}
	call(owner, enable, 409)
	var files bool
	if err := db.QueryRow("SELECT can_files FROM arclet_cloud_data.dev_access WHERE game=$1 AND version=$2 AND sha512=$3", scope.Game, *scope.Version, scope.ServiceBuild).Scan(&files); err != nil || files {
		t.Fatal("file access changed")
	}
	return func() {
		t.Helper()
		response = call(owner, status, 200)
		var data struct {
			Collections []struct {
				Name         string
				Items, Bytes int
			}
		}
		if json.Unmarshal(response, &data) != nil || len(data.Collections) != 1 || data.Collections[0].Name != "inventory" || data.Collections[0].Items != 1 || data.Collections[0].Bytes != 10 {
			t.Fatal("incorrect owner usage", string(response))
		}
		for _, private := range []string{"qty", "slot1", "thumbnail", "owner_id", "device", "credential", "session"} {
			if bytes.Contains(response, []byte(private)) {
				t.Fatal("non-aggregate owner data")
			}
		}
		if os.Getenv("ARCLET_ISOLATED_CLOUD_BROWSER") == "1" {
			testCloudBrowser(t, db, owner, scope.Game)
		}
		disable := enable
		disable.Action = "disable"
		call(owner, disable, 200)
		call(owner, disable, 409)
		call(owner, enable, 200)
		for i := 1; i < cloudCollectionLimit; i++ {
			if i == 1 && os.Getenv("ARCLET_ISOLATED_CLOUD_BROWSER") == "1" {
				continue
			}
			create.Name = strings.Repeat("x", i)
			call(owner, create, 200)
		}
		create.Name = "other"
		if !bytes.Contains(call(owner, create, 429), []byte("quota_collections")) {
			t.Fatal("missing quota error")
		}
		t.Log("Cloud Data Console: Dev web owner created an owner-only collection and enabled signed version. Real bridge write counted; no private record/Files data; cross-origin, foreign owner, production, stale version and quota refused.")
	}
}

// Optional real browser against this same temporary SQL fixture. The app
// shell and all identity, owner and service API calls use repository code.
func testCloudBrowser(t *testing.T, db *sql.DB, owner, game string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identity(db, &hub{db: db}))
	mux.Handle("POST /api/v1/developer/services/{game}", serviceSettings(db))
	mux.HandleFunc("GET /developer/games/{game}/{$}", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "../web/index.html") })
	mux.Handle("GET /id/", http.StripPrefix("/id/", http.FileServer(http.Dir("../web/dist"))))
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	cmd := exec.Command("python3", "../tests/cloud_console_browser.py", srv.URL, game)
	cmd.Stdin = strings.NewReader(owner)
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("isolated Cloud Data browser failed: %v: %s", e, b)
	} else {
		t.Log(string(b))
	}
}
