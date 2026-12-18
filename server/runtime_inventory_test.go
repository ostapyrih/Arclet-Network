package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func verifyIsolatedRuntimeInventory(t *testing.T, db *sql.DB) {
	t.Helper()
	t.Setenv("ARCLET_ENV", realmDevelopment)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := db.Exec(q, args...)
		must(err)
	}
	owner, other := secret(32), secret(32)
	exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,1,now()+interval '1 hour'),($2,2,now()+interval '1 hour')", digest(owner), digest(other))
	exec(`INSERT INTO developer_projects(game,owner_id,title) VALUES('runtime-isolated',1,'Isolated Runtime'),('runtime-other',2,'Other Runtime');
 INSERT INTO session_policy(game,version,capacity,wasm,relay,player_create,can_save)
 VALUES('runtime-isolated',240,2,true,false,true,false),('runtime-other',240,2,true,false,true,false)`)
	exec(`INSERT INTO match_modules(game,version,wasm,rpc) VALUES('runtime-isolated',240,$1,false),('runtime-other',240,$1,false)`, instanceWASM())
	exec(`INSERT INTO runtime_templates(game,name,version,seats,limit_instances,idle_seconds,always_on)
 VALUES('runtime-isolated','hangar',240,2,1,120,true),('runtime-other','secret',240,2,1,120,true)`)
	var id, otherID int64
	must(db.QueryRow(`INSERT INTO runtime_instances(game,template,version,instance_key,desired)
 VALUES('runtime-isolated','hangar',240,'real-sector','running') RETURNING id`).Scan(&id))
	must(db.QueryRow(`INSERT INTO runtime_instances(game,template,version,instance_key,desired)
 VALUES('runtime-other','secret',240,'foreign-sector','stopped') RETURNING id`).Scan(&otherID))
	exec("INSERT INTO runtime_instance_events(instance_id,event) VALUES($1,'foreign-event')", otherID)
	h, err := beginHub(db, 0)
	must(err)
	defer h.shutdown()
	if !h.startRuntimeManager(t.Context()) {
		t.Fatal("Development Runtime manager wasn't started")
	}
	_, err = h.ensureInstance(t.Context(), id)
	must(err)
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identity(db, h))
	mux.HandleFunc("POST /api/v1/developer/runtime/{game}", h.runtimeAdmin)
	const runtime = "/api/v1/developer/runtime/runtime-isolated"
	do := func(path, token, body string, status int) []byte {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("bad Runtime response: %s %d: %s", path, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	for _, realm := range []string{realmDevelopment, realmTesters} {
		var report result
		must(json.Unmarshal(do("/api/v1/id/usage", owner, fmt.Sprintf(`{"game":"runtime-isolated","environment":%q}`, realm), 200), &report))
		s := report.Usage[0].Services.Scope
		if report.Usage[0].Realm != realm || s.Runtime != scopeRuntimeShared || s.Diagnostics != scopeShared || s.Matchmaking != scopeShared {
			t.Fatalf("inventory and diagnostics are different scopes: %+v", s)
		}
		body := fmt.Sprintf(`{"action":"list","environment":%q}`, realm)
		var view struct {
			Deployment, Environment                  string
			Available, Shared, ReadOnly, WorkerReady bool
			Instances                                []instanceRecord
			Templates                                []instanceSpec
		}
		raw := do(runtime, owner, body, 200)
		must(json.Unmarshal(raw, &view))
		if !view.Available || !view.Shared || !view.ReadOnly || !view.WorkerReady ||
			view.Environment != realm || view.Deployment != "Development" || len(view.Instances) != 1 || len(view.Templates) != 1 ||
			view.Instances[0].ID != id || view.Instances[0].Key != "real-sector" || view.Instances[0].State != "ready" ||
			view.Instances[0].Manageable == nil || *view.Instances[0].Manageable || view.Templates[0].Template != "hangar" ||
			bytes.Contains(raw, []byte("foreign-sector")) {
			t.Fatalf("expected real, same-project, shared worker inventory: %s", raw)
		}
		do(runtime, other, body, 404)
		do("/api/v1/developer/runtime/runtime-other", owner, body, 404)
		events := do(runtime, owner, fmt.Sprintf(`{"action":"events","id":%d,"environment":%q}`, id, realm), 200)
		if !bytes.Contains(events, []byte(`"started"`)) || !bytes.Contains(events, []byte(`"readOnly":true`)) {
			t.Fatalf("scoped worker events missing: %s", events)
		}
		events = do(runtime, owner, fmt.Sprintf(`{"action":"events","id":%d,"environment":%q}`, otherID, realm), 200)
		if !bytes.Contains(events, []byte(`"events":[]`)) || bytes.Contains(events, []byte("foreign-event")) {
			t.Fatalf("foreign project events in scoped response: %s", events)
		}
		do(runtime, owner, fmt.Sprintf(`{"action":"stop","id":%d,"environment":%q}`, id, realm), 409)
	}
	raw := do(runtime, owner, `{"action":"list","environment":"production"}`, 200)
	if !bytes.Contains(raw, []byte(`"available":false`)) || bytes.Contains(raw, []byte("real-sector")) {
		t.Fatalf("test worker was relabeled Store: %s", raw)
	}
	var desired string
	must(db.QueryRow("SELECT desired FROM runtime_instances WHERE id=$1", id).Scan(&desired))
	if desired != "running" {
		t.Fatalf("a scoped read/mutation denial changed a real server: %s", desired)
	}
}
