package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestProfileBoundaries(t *testing.T) {
	var p runtimeProfiles
	k := serviceBuildKey{"demo", realmDevelopment, strings.Repeat("a", 128), 1}
	reply, _ := p.command(k, 1, "start", "", 0)
	id := reply.(map[string]any)["capture"].(string)
	for _, env := range []string{realmTesters, realmProduction, ""} {
		other := k
		other.Environment = env
		p.add(other, runtimePoint{Action: "foreign"})
	}
	if _, ok := p.command(k, 2, "read", id, 0); ok {
		t.Fatal("owner")
	}
	p.command(k, 1, "pause", id, 0)
	p.add(k, runtimePoint{Action: "paused"})
	p.command(k, 1, "resume", id, 0)
	for i := range profileLimit + 3 {
		p.add(k, runtimePoint{Instance: int64(i)})
	}
	out, _ := p.command(k, 1, "read", id, 0)
	rows := out.(map[string]any)
	if rows["lost"] != int64(3) || rows["points"].([]runtimePoint)[0].Instance != 3 {
		t.Fatal("ring or scope")
	}
	p.runs[k].start = time.Now().Add(-6 * time.Minute)
	if _, ok := p.command(k, 1, "read", id, 0); ok {
		t.Fatal("expired")
	}
}
func TestStudioRuntimeProfile(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_SERVICES") != "1" {
		t.Skip("requires isolated PostgreSQL")
	}
	db, _ := isolatedLoopbackDSN(t)
	h := hub{db: db}
	k := serviceBuildKey{"demo", realmDevelopment, strings.Repeat("a", 128), 1}
	exec := func(q string, args ...any) {
		if _, e := db.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES ('GardenAuthor','a','b','c'),('GardenTester','d','e','f')")
	exec("INSERT INTO developer_projects(game,owner_id,title) VALUES('demo',1,'Test')")
	owner, guest := secret(32), secret(32)
	exec("INSERT INTO developer_cli_tokens(digest,account_id) VALUES($1,1),($2,2)", digest(owner), digest(guest))
	exec("INSERT INTO developer_builds(project,sha512,version,bytes,architectures,policy) VALUES('demo',$1,1,100,'esp32',1)", k.SHA512)
	code := serviceWASMFixture(true, false)
	exec("INSERT INTO service_builds(game,environment,version,build_sha512,capacity,player_create,relay,wasm,rpc) VALUES('demo','development',1,$1,4,false,false,$2,true)", k.SHA512, code)
	var id string
	post := func(token, hash, action string, status int) map[string]any {
		body, _ := json.Marshal(map[string]any{"action": action, "capture": id, "version": 1, "method": "health", "buildSHA512": hash})
		r := httptest.NewRequest("POST", "/", bytes.NewReader(body))
		r.SetPathValue("game", "demo")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.runtimeProfile(w, r)
		if w.Code != status {
			t.Fatalf("%s status %d want %d", action, w.Code, status)
		}
		var result map[string]any
		if status == 200 {
			if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
				t.Fatal(e)
			}
		}
		return result
	}
	post(guest, k.SHA512, "start", 403)
	post(owner, strings.Repeat("b", 128), "start", 403)
	id = post(owner, k.SHA512, "start", 200)["capture"].(string)
	vm, e := newVM(code)
	if e != nil {
		t.Fatal(e)
	}
	defer vm.close()
	here, there := nodePipe()
	node := &engine{link: there}
	node.sampling.Store(true)
	if e = node.dispatch(&room{spec: roomSpec{Profiled: true, Instance: &instanceRun{ID: 7, Generation: 2}}, machine: vm}, 3, 0, nil); e != nil {
		t.Fatal(e)
	}
	point, _ := here.next()
	h.profiles.add(k, *point.Point)
	if post(owner, k.SHA512, "probe", 200)["failed"] != false {
		t.Fatal("probe")
	}
	post(guest, k.SHA512, "read", 403)
	rows := post(owner, k.SHA512, "read", 200)["points"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["memoryBytes"] != float64(65536) {
		t.Fatal(rows)
	}
	exec("DELETE FROM developer_cli_tokens WHERE account_id=1")
	post(owner, k.SHA512, "read", 403)
}
