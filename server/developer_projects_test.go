package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestDeveloperProjectsForCLI(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_BUILD_CAPABILITY") != "1" {
		t.Skip("requires temporary loopback PostgreSQL")
	}
	db := isolatedLoopbackBuildDB(t)
	token := func(nick string) string {
		t.Helper()
		var id int64
		if err := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", nick).Scan(&id); err != nil {
			t.Fatal(err)
		}
		key := secret(32)
		if _, err := db.Exec("INSERT INTO developer_cli_tokens(digest,account_id) VALUES($1,$2)", digest(key), id); err != nil {
			t.Fatal(err)
		}
		return key
	}
	owner, other := token("ProjectOwner"), token("ProjectOther")
	mux, projects := http.NewServeMux(), developerProjects(db)
	mux.Handle("GET /api/v1/developer/projects", projects)
	mux.Handle("POST /api/v1/developer/projects", projects)
	mux.Handle("GET /api/v1/developer/projects/{game}", projects)
	call := func(method, path, token, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/developer/projects"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, w.Code, want, w.Body)
		}
		return w.Body.String()
	}
	const garden = `{"game":"garden","name":{"en":"Garden","uk":"Сад"},"description":{"en":"Grow it"}}`
	call("GET", "", secret(32), "", 401)
	if got := call("GET", "", owner, "", 200); !strings.Contains(got, `"projects":[]`) || !strings.Contains(got, "ProjectOwner") {
		t.Fatal(got)
	}
	call("GET", "/garden", owner, "", 404)
	call("POST", "", owner, `{"game":"Garden!","name":{"en":"Garden"}}`, 422)
	call("POST", "", owner, `{"game":"garden","name":{}}`, 422)
	call("POST", "", owner, `{"game":"garden","name":{"en":"Garden"},"owner_id":1}`, 400)
	call("POST", "", owner, `{"game":"store","name":{"en":"Store"}}`, 409)
	call("POST", "", owner, garden, 201)
	call("POST", "", owner, garden, 200) // the same command again is not an error
	call("POST", "", other, garden, 409)
	call("GET", "/garden", other, "", 404)
	var got struct {
		Nick    string
		Project struct {
			Game                 string
			Owned                bool
			Uploads, Submissions []any
		}
	}
	raw := call("GET", "/garden", owner, "", 200)
	if err := json.Unmarshal([]byte(raw), &got); err != nil || got.Nick != "ProjectOwner" || !got.Project.Owned ||
		got.Project.Uploads == nil || !strings.Contains(raw, "Сад") || !strings.Contains(raw, "Grow it") {
		t.Fatal(err, raw)
	}
	if list := call("GET", "", other, "", 200); strings.Contains(list, "garden") {
		t.Fatal("another account sees the project")
	}
}
