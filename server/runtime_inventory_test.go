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
	// Never infer a lane from the process name or a historical template version.
	for _, realm := range []string{realmDevelopment, realmTesters, realmProduction} {
		body := fmt.Sprintf(`{"action":"list","environment":%q}`, realm)
		raw := do(runtime, owner, body, 200)
		var view struct {
			Environment                              string
			Available, Shared, ReadOnly, WorkerReady bool
			Instances                                []instanceRecord
			Templates                                []instanceSpec
		}
		must(json.Unmarshal(raw, &view))
		if !view.Available || view.Shared || view.ReadOnly || !view.WorkerReady || view.Environment != realm || len(view.Instances) != 0 || len(view.Templates) != 0 || bytes.Contains(raw, []byte("real-sector")) {
			t.Fatalf("unproven Runtime row visible: %s", raw)
		}
		do(runtime, other, body, 404)
		for _, id := range []int64{id, otherID} {
			do(runtime, owner, fmt.Sprintf(`{"action":"events","id":%d,"environment":%q}`, id, realm), 404)
			do(runtime, owner, fmt.Sprintf(`{"action":"stop","id":%d,"environment":%q}`, id, realm), 404)
		}
	}
	var desired string
	must(db.QueryRow("SELECT desired FROM runtime_instances WHERE id=$1", id).Scan(&desired))
	if desired != "running" {
		t.Fatalf("a scoped read/mutation denial changed a real server: %s", desired)
	}
}
