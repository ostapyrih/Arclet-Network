package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func verifyServicesRealms(t *testing.T, db *sql.DB) {
	t.Helper()
	t.Setenv("ARCLET_ENV", realmProduction)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) {
		t.Helper()
		_, e := db.Exec(q, args...)
		must(e)
	}
	auth, other := secret(32), secret(32)
	exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,1,now()+interval '1 hour'),($2,2,now()+interval '1 hour')", digest(auth), digest(other))
	const game = "garden"
	storeHash := strings.Repeat("a", 128)
	draftHash := strings.Repeat("b", 128)
	sharedHash := strings.Repeat("c", 128)
	unsharedHash := strings.Repeat("d", 128)
	assignedHash := strings.Repeat("e", 128)
	expiredHash := strings.Repeat("f", 128)
	shadowHash := strings.Repeat("0", 128)
	exec(`INSERT INTO developer_builds(project,sha512,version,bytes,architectures,policy,original_release)
 VALUES('garden',$1,401,512,'ESP32,WASM',1392575501,true),
 ('garden',$2,402,512,'ESP32,WASM',1392575501,false),
 ('garden',$3,407,512,'ESP32,WASM',1392575501,true)`, storeHash, draftHash, shadowHash)
	exec(`INSERT INTO development_modules VALUES('garden',402,$1),('garden',407,$2)`, draftHash, shadowHash)
	key := randBytesForServiceFixture()
	for _, x := range []struct {
		hash    string
		version int
		shared  bool
		age     time.Duration
	}{
		{sharedHash, 403, true, 0}, {unsharedHash, 404, false, 0}, {assignedHash, 405, false, 0}, {expiredHash, 406, true, 29 * 24 * time.Hour},
	} {
		permit, start, end, err := issueTestPermit(key, game, x.hash, time.Now().Add(-time.Minute-x.age))
		must(err)
		exec(`INSERT INTO developer_builds(project,sha512,version,bytes,architectures,policy,test_shared,test_permit,test_signed_at,test_expires_at)
 VALUES('garden',$1,$2,512,'ESP32,WASM',1392575501,$3,$4,$5,$6)`, x.hash, x.version, x.shared, permit, start, end)
	}
	device := digest(secret(32))
	exec("INSERT INTO consoles(device,owner_id) VALUES($1,1)", device)
	exec(`INSERT INTO commands(device,requester,game,operation,state,expires,build_hash)
 VALUES($1,1,'garden','test','running',now()+interval '10 minutes',$2)`, device, assignedHash)
	exec(`INSERT INTO session_policy(game,version,capacity,wasm,relay,player_create,can_save)
 VALUES('garden',401,2,true,true,true,false),('garden',402,2,true,true,true,false),('garden',407,2,true,true,true,false)`)
	exec(`INSERT INTO match_modules(game,version,wasm,rpc) VALUES('garden',401,$1,true),('garden',402,$1,true),('garden',407,$1,true)`, serviceWASMFixture(false, false))
	// Historical first-party catalog registration has no Developer submission.
	// Use the normal Store import's actual registration entry, not an invented
	// receipt, and ensure the scoped view keeps its live WASM inventory.
	must(registerStoreSessionModule(db, catalogGame{ID: game, Sessions: &sessionPolicy{Max: 2, WASM: true}}, 408, instanceWASM(), false))
	// Unpublished metadata alone is not evidence that an untagged row is Store.
	exec(`INSERT INTO session_policy(game,version,capacity,wasm,relay,player_create,can_save)
 VALUES('garden',409,2,true,false,false,false)`)

	exec(`UPDATE developer_projects SET sdk_manifest='{"achievements":[{"id":"draft_only","title":"Draft","goal":1}]}' WHERE game='garden';
 INSERT INTO achievements(account_id,game,code,title,goal,progress) VALUES(1,'garden','untagged','Not scoped',1,1)`)
	exec(`INSERT INTO developer_build_achievement_declarations VALUES
 ('garden',$1,'[{"id":"released","title":"Store award","goal":1}]'),
 ('garden',$2,'[{"id":"test_only","title":"Test award","goal":3}]')`, storeHash, sharedHash)
	// The production presentation comes from the immutable released review, not
	// the SDK draft nor the disconnected historical achievements counter.
	exec(`INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets,status)
 VALUES('garden',$1,'Garden','','Garden','','{}','published')`, storeHash)
	exec(`INSERT INTO service_usage VALUES('garden',date_trunc('month',now()),'fixture',0,0,0,0,77,0,0,0)`)
	exec(`INSERT INTO matchmaking_queues(game,version,transport,seats,enabled,analytics_since,matched_count)
 VALUES('garden',401,'wasm',2,true,now(),123),('garden',402,'wasm',2,true,now(),321),('garden',407,'wasm',2,true,now(),654);
 INSERT INTO matchmaking_outcomes VALUES ('garden',401,date_trunc('hour',now(),'UTC'),'matched',12,4),
 ('garden',402,date_trunc('hour',now(),'UTC'),'matched',99,8);
 INSERT INTO runtime_templates(game,name,version,seats,limit_instances,idle_seconds)
 VALUES ('garden','store-room',401,2,1,120),('garden','private-room',402,2,1,120),('garden','shadow-room',407,2,1,120),
 ('garden','catalog-room',408,2,1,120),('garden','no-module-room',409,2,1,120)`)
	var released, private, catalog int64
	must(db.QueryRow("INSERT INTO runtime_instances(game,template,version,instance_key,desired) VALUES('garden','store-room',401,'public-sector','stopped') RETURNING id").Scan(&released))
	must(db.QueryRow("INSERT INTO runtime_instances(game,template,version,instance_key,desired) VALUES('garden','private-room',402,'private-sector','stopped') RETURNING id").Scan(&private))
	must(db.QueryRow("INSERT INTO runtime_instances(game,template,version,instance_key,desired) VALUES('garden','catalog-room',408,'catalog-sector','running') RETURNING id").Scan(&catalog))

	exec("INSERT INTO runtime_instance_events(instance_id,event) VALUES($1,'store-event'),($2,'private-event'),($3,'catalog-event')", released, private, catalog)

	for _, realm := range []string{realmProduction, realmDevelopment, realmTesters} {
		tx, err := db.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
		must(err)
		now := time.Now().UTC()
		out := result{Code: monthStart(now).Format("2006-01")}
		err = scopedUsageReport(t.Context(), tx, 1, request{Game: game, Environment: realm}, &out, monthStart(now), now)
		must(tx.Rollback())
		if err != nil {
			t.Fatalf("%s scope: %v", realm, err)
		}
	}
	h, e := beginHub(db, 0)
	must(e)
	defer h.shutdown()
	if !h.startRuntimeManager(t.Context()) {
		t.Fatal("Production Runtime manager wasn't started")
	}
	_, e = h.ensureInstance(t.Context(), catalog)
	must(e)

	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identity(db, h))
	mux.Handle("POST /api/v1/developer/matchmaking/{game}", queueSettings(db))
	mux.Handle("GET /api/v1/developer/matchmaking/{game}/analytics", queueAnalyticsHTTP(db))
	mux.HandleFunc("POST /api/v1/developer/runtime/{game}", h.runtimeAdmin)
	mux.Handle("GET /api/v1/developer/achievement-publication/{game}", achievementPublication(db, nil))
	mux.Handle("GET /api/v1/developer/achievement-drafts/{game}", achievementDrafts(db))
	mux.Handle("POST /api/v1/developer/achievement-drafts/{game}", achievementDrafts(db))
	do := func(method, path, token, body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		if method == http.MethodPost {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d want %d: %s", method, path, w.Code, want, w.Body)
		}
		return w.Body.Bytes()
	}
	usage := func(selected, ownerToken string, want int) gameUsage {
		t.Helper()
		p := do(http.MethodPost, "/api/v1/id/usage", ownerToken, fmt.Sprintf(`{"game":"garden","environment":%q}`, selected), want)
		if want != 200 {
			return gameUsage{}
		}
		var out result
		must(json.Unmarshal(p, &out))
		if len(out.Usage) != 1 {
			t.Fatalf("no matching game: %s", p)
		}
		return out.Usage[0]
	}
	checkRaw := func(body []byte, want string, forbidden ...string) {
		t.Helper()
		if want != "" && !bytes.Contains(body, []byte(want)) {
			t.Fatalf("missing %q: %s", want, body)
		}
		for _, x := range forbidden {
			if bytes.Contains(body, []byte(x)) {
				t.Fatalf("unexpected %q: %s", x, body)
			}
		}
	}

	prod := usage(realmProduction, auth, 200)
	if prod.Realm != realmProduction || prod.Environment != "Production" || prod.Services.Scope.Matchmaking != scopeAvailable ||
		prod.Services.Scope.Runtime != scopeAvailable || prod.Calls != 77 || prod.Services.Achievements != nil {
		t.Fatalf("wrong production service view: %+v %+v", prod, prod.Services)
	}
	checkRaw(prod.Services.Releases, `"version":401`, `"version":402`, `"version":407`)
	checkRaw(prod.Services.Queues, `"matched_count":123`, `"matched_count":321`, `"matched_count":654`)
	if legacy := usage("", auth, 200); legacy.Realm != "" || legacy.Services.Scope != nil || legacy.Services.Achievements == nil {
		t.Fatal("legacy callers did not keep their prior response")
	}
	usage(realmProduction, other, 401)
	usage("made-up", auth, 409)
	test := usage(realmTesters, auth, 200)
	if test.Realm != realmTesters || test.Environment != "Production" || test.Calls != 0 || test.Services.Achievements != nil ||
		test.Services.Scope.Matchmaking != scopeOther || test.Services.Scope.Achievements != "test-builds" || (test.Services.TestAchievementBuilds == nil || len(*test.Services.TestAchievementBuilds) != 2) {
		buf, _ := json.Marshal(test)
		t.Fatalf("test view wrong: %s", buf)
	}
	tb, _ := json.Marshal(test.Services.TestAchievementBuilds)
	checkRaw(tb, sharedHash, unsharedHash, expiredHash, storeHash, draftHash, shadowHash)
	checkRaw(tb, assignedHash)
	checkRaw(tb, `"declarations":null`)
	checkRaw(tb, `"test_only"`)
	dev := usage(realmDevelopment, auth, 200)
	if dev.Services.Scope.RPCProbe || dev.Services.Scope.Achievements != "drafts" || string(dev.Services.Releases) != "[]" || dev.Calls != 0 {
		t.Fatal("Production tried to expose live Development data")
	}

	queue := "/api/v1/developer/matchmaking/garden"
	analytics := func(v int, realm string, expect int) []byte {
		t.Helper()
		return do(http.MethodGet, fmt.Sprintf("%s/analytics?version=%d&window=24h&environment=%s", queue, v, realm), auth, "", expect)
	}
	checkRaw(analytics(401, realmTesters, 200), `"available":false`, `"matched":4`)
	checkRaw(analytics(401, realmProduction, 200), `"matched":4`)
	checkRaw(analytics(401, realmProduction, 200), `"available":true`)
	analytics(402, realmProduction, 404)
	analytics(407, realmProduction, 404)
	do(http.MethodPost, queue, auth, `{"version":401,"enabled":false,"environment":"testers"}`, 409)
	do(http.MethodPost, queue, auth, `{"version":402,"enabled":false,"environment":"production"}`, 409)
	do(http.MethodPost, queue, auth, `{"version":401,"enabled":false,"environment":"production"}`, 204)
	var on bool
	must(db.QueryRow("SELECT enabled FROM matchmaking_queues WHERE game='garden' AND version=402").Scan(&on))
	if !on {
		t.Fatal("wrong realm mutated private queue")
	}

	runtime := "/api/v1/developer/runtime/garden"
	inventory := do(http.MethodPost, runtime, auth, `{"action":"list","environment":"production"}`, 200)
	checkRaw(inventory, "public-sector", "private-sector", "shadow-room", "no-module-room")
	checkRaw(inventory, "catalog-sector")
	var visible struct {
		Templates []struct {
			Template   string
			Manageable bool
		}
		Instances []instanceRecord
	}
	must(json.Unmarshal(inventory, &visible))
	if len(visible.Templates) != 2 || visible.Templates[0].Template != "catalog-room" || visible.Templates[0].Manageable ||
		visible.Templates[1].Template != "store-room" || !visible.Templates[1].Manageable || len(visible.Instances) != 2 {
		t.Fatalf("scope lost live rows or claimed write authority: %s", inventory)
	}
	for _, i := range visible.Instances {
		if i.Manageable == nil || *i.Manageable != (i.ID == released) || (i.ID == catalog && i.State != "ready") {
			t.Fatalf("instance permission doesn't match the write gate: %s", inventory)
		}
	}
	checkRaw(do(http.MethodPost, runtime, auth, fmt.Sprintf(`{"action":"events","id":%d,"environment":"production"}`, catalog), 200), "catalog-event")
	do(http.MethodPost, runtime, auth, fmt.Sprintf(`{"action":"stop","id":%d,"environment":"production"}`, catalog), 404)
	do(http.MethodPost, runtime, auth, `{"action":"start","template":"catalog-room","key":"next","environment":"production"}`, 404)
	do(http.MethodPost, runtime, auth, `{"action":"configure","environment":"production","spec":{"template":"catalog-room","version":408,"seats":2,"limit":1,"idleSeconds":120}}`, 409)
	checkRaw(do(http.MethodPost, runtime, auth, `{"action":"list","environment":"testers"}`, 200), `"available":false`, "public-sector", "private-sector")
	checkRaw(do(http.MethodPost, runtime, auth, fmt.Sprintf(`{"action":"events","id":%d,"environment":"production"}`, private), 200),
		`"events":[]`, "private-event")
	checkRaw(do(http.MethodPost, runtime, auth, fmt.Sprintf(`{"action":"events","id":%d,"environment":"production"}`, released), 200), "store-event")
	do(http.MethodPost, runtime, auth, fmt.Sprintf(`{"action":"retire","id":%d,"environment":"production"}`, private), 404)
	do(http.MethodPost, runtime, auth, fmt.Sprintf(`{"action":"retire","id":%d,"environment":"testers"}`, released), 409)
	do(http.MethodPost, runtime, auth, `{"action":"configure","environment":"production","spec":{"template":"private-room","version":401,"seats":2,"limit":1,"idleSeconds":120}}`, 409)
	do(http.MethodPost, runtime, auth, `{"action":"configure","environment":"production","spec":{"template":"new-store","version":401,"seats":2,"limit":1,"idleSeconds":120}}`, 200)

	drafts := "/api/v1/developer/achievement-drafts/garden"
	pub := "/api/v1/developer/achievement-publication/garden"
	checkRaw(do(http.MethodGet, drafts+"?environment=development", auth, "", 200), "draft_only", "test_only", "released")
	do(http.MethodGet, drafts+"?environment=production", auth, "", 409)
	checkRaw(do(http.MethodGet, pub+"?environment=production", auth, "", 200), "released", "draft_only", "test_only")
	do(http.MethodGet, pub+"?environment=testers", auth, "", 409)
	do(http.MethodPost, drafts+"?environment=testers", auth, `{"code":"draft_only"}`, 409)

	// The same application on a physically isolated Development deployment
	// must never let a Production selector change authority or show Store
	// telemetry. The registered Development digest remains useful for RPC.
	t.Setenv("ARCLET_ENV", realmDevelopment)
	isolated := usage(realmDevelopment, auth, 200)
	if isolated.Environment != "Development" || isolated.Realm != realmDevelopment ||
		isolated.Services.Scope.Matchmaking != scopeShared || !isolated.Services.Scope.RPCProbe || isolated.Calls != 0 {
		t.Fatalf("wrong isolated development coverage: %+v %+v", isolated, isolated.Services)
	}
	checkRaw(isolated.Services.Releases, draftHash, storeHash, assignedHash)
	do(http.MethodGet, pub+"?environment=production", auth, "", 409)
	checkRaw(analytics(401, realmProduction, 200), `"available":false`, `"matched":4`)
	checkRaw(analytics(402, realmDevelopment, 200), `"available":false`, `"matched":8`)
	checkRaw(do(http.MethodPost, runtime, auth, `{"action":"list","environment":"production"}`, 200), `"available":false`, "public-sector")
	// Relabeling a primary DB via environment variable isn't isolation.
	checkRaw(do(http.MethodPost, runtime, auth, `{"action":"list","environment":"development"}`, 200), `"available":false`, "public-sector", "private-sector", "catalog-sector")
	do(http.MethodPost, runtime, auth, `{"action":"configure","environment":"development","spec":{"template":"forged","version":402,"seats":2,"limit":1,"idleSeconds":120}}`, 409)
	do(http.MethodPost, queue, auth, `{"version":402,"enabled":false,"environment":"development"}`, 409)
	var n int
	must(db.QueryRowContext(context.Background(), "SELECT count(*) FROM runtime_templates WHERE game='garden' AND name='forged'").Scan(&n))
	if n != 0 {
		t.Fatal("logical environment selection mutated the isolated runtime")
	}
}
