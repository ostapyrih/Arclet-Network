package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

const placementRevision = "1111111111111111111111111111111111111111111111111111111111111111"

func placementFixtureAdmission(_ context.Context, in request) error {
	if in.CatalogRevision != placementRevision || in.Version == nil || *in.Version != 65536 || (in.Game != "newgame" && in.Game != "present" && in.Game != "blocks") {
		return errCatalogEditionChanged
	}
	return nil
}
func TestConsolePlacementHTTP(t *testing.T) {
	dsn := os.Getenv("ARCLET_PLACEMENT_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = migrateFrom(t.Context(), db, "../migrations"); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	type principal struct {
		id            int64
		cookie, token string
		slot          int
	}
	mk := func(slot int) principal {
		t.Helper()
		u := principal{cookie: secret(32), token: secret(32), slot: slot}
		if err := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", "Place"+secret(6)).Scan(&u.id); err != nil {
			t.Fatal(err)
		}
		exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '1 hour')", digest(u.cookie), u.id)
		return u
	}
	owner, guest, outsider := mk(0), mk(1), mk(2)
	device := secret(32)
	d := digest(device)
	var console int64
	if err := db.QueryRow("INSERT INTO consoles(device,owner_id) VALUES($1,$2) RETURNING number", d, owner.id).Scan(&console); err != nil {
		t.Fatal(err)
	}
	defer func() {
		exec("DELETE FROM commands WHERE device=$1", d)
		exec("DELETE FROM sessions WHERE account_id IN ($1,$2,$3)", owner.id, guest.id, outsider.id)
		exec("DELETE FROM profile_links WHERE device=$1", d)
		exec("DELETE FROM consoles WHERE device=$1", d)
		exec("DELETE FROM accounts WHERE id IN ($1,$2,$3)", owner.id, guest.id, outsider.id)
	}()
	for _, u := range []principal{owner, guest} {
		exec("INSERT INTO profile_links(device,slot,account_id) VALUES($1,$2,$3)", d, u.slot, u.id)
		exec("INSERT INTO sessions(digest,account_id,device,slot,expires) VALUES($1,$2,$3,$4,now()+interval '1 hour')", digest(u.token), u.id, d, u.slot)
	}
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identityWithCatalog(db, nil, dispatchStore, activeNativeBuildStorage(), placementFixtureAdmission))
	type obj = map[string]any
	call := func(op, content, cookie string, body []byte, expected int) []byte {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/id/"+op, bytes.NewReader(body))
		r.Header.Set("Content-Type", content)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatalf("%s returned %d, want %d: %s", op, w.Code, expected, w.Body)
		}
		return w.Body.Bytes()
	}
	web := func(u principal, op string, body obj, expected int) []byte {
		t.Helper()
		if body == nil {
			body = obj{}
		}
		if op == "enqueue" {
			body["catalog_revision"], body["version"] = placementRevision, 65536
		}
		body["console"] = console
		b, _ := json.Marshal(body)
		return call(op, "application/json", u.cookie, b, expected)
	}
	fw := func(u principal, op string, body obj, expected int) []byte {
		t.Helper()
		if body == nil {
			body = obj{}
		}
		body["device"], body["token"], body["slot"] = device, u.token, u.slot
		data, _ := json.Marshal(body)
		return call(op, "application/json", "", data, expected)
	}
	packet := javaMediaFixture(7)
	upload := func(target string, u principal, expected int) []byte {
		t.Helper()
		return call(fmt.Sprintf("import?console=%d%s", console, target), "application/octet-stream", u.cookie, packet, expected)
	}
	fresh := func(free int64) obj {
		return obj{"games": obj{"present": 1}, "storage": obj{"internal": obj{"state": "mounted", "total": int64(10000), "free": free}, "sd": obj{"state": "unknown"}}}
	}
	web(outsider, "enqueue", obj{"game": "newgame", "operation": "install", "storage_target": "sd"}, 401)
	upload("&storage_target=sd", guest, 422)
	upload("&storage_target=bad", guest, 400)
	fw(owner, "sync?java=1&placement=1", fresh(16), 200)
	got := upload("&storage_target=internal", guest, 507)
	if !bytes.Contains(got, []byte(fmt.Sprintf("need:%d", len(packet)-16))) {
		t.Fatalf("wrong available-byte diagnostic: %s", got)
	}
	exec("UPDATE consoles SET seen=now()-interval '2 minutes' WHERE device=$1", d)
	upload("&storage_target=internal", guest, 200) // old report cannot reject
	var job int64
	if err := db.QueryRow("SELECT id FROM commands WHERE device=$1 AND game=$2", d, suite(packet)).Scan(&job); err != nil {
		t.Fatal(err)
	}
	absent := func(b []byte) {
		t.Helper()
		if !bytes.Contains(b, []byte(`"command":{}`)) {
			t.Fatalf("legacy firmware saw explicit request: %s", b)
		}
	}
	absent(fw(owner, "pending", nil, 200))
	check := func(b []byte) {
		t.Helper()
		if !bytes.Contains(b, []byte(`"storage_target":"internal"`)) || !bytes.Contains(b, []byte(fmt.Sprintf(`"package_bytes":%d`, len(packet)))) {
			t.Fatalf("placement metadata changed or omitted: %s", b)
		}
	}
	check(fw(owner, "pending?placement=1", nil, 200))
	web(guest, "accept", obj{"job": job}, 401)
	web(owner, "accept", obj{"job": job}, 200)
	absent(fw(owner, "sync?java=1", fresh(16), 200))
	check(fw(owner, "sync?java=1&placement=1", fresh(16), 200))
	fw(owner, "package", obj{"job": job}, 401)
	if b := fw(owner, "package?placement=1", obj{"job": job}, 200); !bytes.Equal(b, packet) {
		t.Fatal("targeted import contents changed")
	}
	fw(owner, "sync?java=1&placement=1", obj{"games": obj{"present": 1}, "job": job, "outcome": "failed", "detail": "need:123"}, 200)
	web(owner, "enqueue", obj{"game": "present", "operation": "update", "storage_target": "sd"}, 400)
	web(owner, "enqueue", obj{"game": "present", "operation": "install", "storage_target": "sd"}, 422)
	web(owner, "enqueue", obj{"game": "present", "operation": "update"}, 200)
	if b := fw(owner, "sync?java=1", fresh(16), 200); bytes.Contains(b, []byte("storage_target")) || !bytes.Contains(b, []byte(`"operation":"update"`)) {
		t.Fatalf("update did not keep default in-place path: %s", b)
	}
	web(owner, "enqueue", obj{"game": "newgame", "operation": "install", "storage_target": "sd"}, 422) // latest older sync revoked capability
	unavailable := fresh(16)
	unavailable["storage"].(obj)["sd"] = obj{"state": "unavailable"}
	fw(owner, "sync?java=1&placement=1", unavailable, 200)
	web(owner, "enqueue", obj{"game": "newgame", "operation": "install", "storage_target": "sd"}, 422)
	exec("UPDATE consoles SET seen=now()-interval '2 minutes' WHERE device=$1", d)
	web(owner, "enqueue", obj{"game": "newgame", "operation": "install", "storage_target": "sd"}, 200)
	for _, arg := range []string{"storage_target", "package_bytes"} {
		if b := web(owner, "devices", nil, 200); !bytes.Contains(b, []byte(arg)) {
			t.Fatalf("queue omitted %s: %s", arg, b)
		}
	}

	view := func(wire []byte) *gameStorageView {
		t.Helper()
		var value struct{ GameStorage *gameStorageView }
		if err := json.Unmarshal(wire, &value); err != nil || value.GameStorage == nil {
			t.Fatalf("missing shared games storage: %s (%v)", wire, err)
		}
		return value.GameStorage
	}
	settings := func(u principal, policy string, revision int64, expected int) []byte {
		return web(u, "storage-preference", obj{"action": "set", "storage_target": policy, "storage_revision": revision}, expected)
	}
	syncPolicy := func(u principal, data obj, expected int) []byte {
		return fw(u, "sync?placement=1&gameprefs=1", obj{"action": "home", "games": obj{}, "gameStorage": data}, expected)
	}
	settings(owner, "sd", 1, 422) // don't seed an existing physical setting from the web
	if b := fw(owner, "sync?placement=1&gameprefs=1", obj{"action": "home", "games": obj{}}, 200); bytes.Contains(b, []byte("gameStorage")) {
		t.Fatal("capability alone seeded a policy")
	}
	seed := view(syncPolicy(owner, obj{"policy": "internal", "baseRevision": 0}, 200))
	settings(guest, "sd", seed.Revision, 401)
	settings(outsider, "sd", seed.Revision, 401)
	held := view(settings(owner, "sd", seed.Revision, 200))
	again := view(settings(owner, "sd", seed.Revision, 200))
	if held.Policy != "internal" || held.Revision != seed.Revision || held.Pending == nil || held.Pending.Policy != "sd" || again.Pending == nil || again.Pending.Revision != held.Pending.Revision {
		t.Fatalf("pending or replay changed policy: %+v %+v", held, again)
	}
	settings(owner, "ask", seed.Revision, 409)
	poll := view(syncPolicy(owner, obj{"policy": "internal", "baseRevision": seed.Revision}, 200))
	if poll.Revision != seed.Revision || poll.Policy != "internal" || poll.Pending == nil || poll.Pending.Revision != held.Pending.Revision {
		t.Fatal("pending became confirmed before device acknowledgement")
	}
	if b := web(guest, "devices", nil, 200); !bytes.Contains(b, []byte(`"policy":"internal"`)) || bytes.Contains(b, []byte(`"pending":{"`)) {
		t.Fatalf("guest setting visibility wrong: %s", b)
	}
	if got := syncPolicy(guest, obj{"policy": "sd", "baseRevision": seed.Revision, "ackRevision": held.Pending.Revision}, 200); bytes.Contains(got, []byte(`"gameStorage":`)) {
		t.Fatal("guest firmware exposed owner preference or changed it")
	}
	syncPolicy(owner, obj{"policy": "sd", "baseRevision": seed.Revision, "dirty": true, "ackRevision": held.Pending.Revision}, 400)
	wrong := view(syncPolicy(owner, obj{"policy": "ask", "baseRevision": seed.Revision, "ackRevision": held.Pending.Revision}, 200))
	if !wrong.Conflict || wrong.Policy != "internal" {
		t.Fatal("wrong policy could acknowledge pending")
	}
	ack := obj{"policy": "sd", "baseRevision": seed.Revision, "ackRevision": held.Pending.Revision}
	confirmed := view(syncPolicy(owner, ack, 200))
	replay := view(syncPolicy(owner, ack, 200))
	if confirmed.Policy != "sd" || confirmed.Revision != held.Pending.Revision || confirmed.Pending != nil || replay.Revision != confirmed.Revision {
		t.Fatalf("bad durable ack %+v %+v", confirmed, replay)
	}
	staged := view(settings(owner, "ask", confirmed.Revision, 200))
	physical := view(syncPolicy(owner, obj{"policy": "internal", "baseRevision": confirmed.Revision, "dirty": true}, 200))
	if !physical.Conflict || physical.Policy != "internal" || physical.Pending != nil || physical.Revision <= staged.Pending.Revision {
		t.Fatal("physical edit did not win the same-base race")
	}
	stale := view(syncPolicy(owner, obj{"policy": "ask", "baseRevision": confirmed.Revision, "ackRevision": staged.Pending.Revision}, 200))
	if !stale.Conflict || stale.Revision != physical.Revision || stale.Policy != "internal" {
		t.Fatal("cancelled pending revision was reused")
	}
	staleDirty := view(syncPolicy(owner, obj{"policy": "sd", "baseRevision": confirmed.Revision, "dirty": true}, 200))
	if !staleDirty.Conflict || staleDirty.Revision != physical.Revision || staleDirty.Policy != "internal" {
		t.Fatal("stale physical edit silently overwrote confirmed policy")
	}
	// Downgraded owner polls only make web controls read-only, not erase policy.
	fw(owner, "sync", obj{"action": "home", "games": obj{}}, 200)
	settings(owner, "ask", physical.Revision, 422)
	if b := web(owner, "devices", nil, 200); !bytes.Contains(b, []byte(`"policy":"internal"`)) {
		t.Fatal("legacy sync erased confirmed setting")
	}
	syncPolicy(owner, obj{"policy": "internal", "baseRevision": physical.Revision}, 200)
	leaving := view(settings(owner, "sd", physical.Revision, 200))
	exec("UPDATE consoles SET owner_id=$2 WHERE device=$1", d, guest.id)
	settings(owner, "ask", physical.Revision, 401)
	if got := syncPolicy(owner, obj{"policy": "sd", "baseRevision": physical.Revision, "ackRevision": leaving.Pending.Revision}, 200); bytes.Contains(got, []byte(`"gameStorage":`)) || !bytes.Contains(got, []byte(`"owner":false`)) {
		t.Fatal("former owner preference was not ignored")
	}
	if reset := syncPolicy(guest, obj{"policy": "sd", "baseRevision": physical.Revision, "ackRevision": leaving.Pending.Revision}, 200); !bytes.Contains(reset, []byte(`"gameStorageReset":true`)) || bytes.Contains(reset, []byte(`"gameStorage":`)) {
		t.Fatalf("old epoch acknowledgement wasn't reset: %s", reset)
	}
	newOwner := view(syncPolicy(guest, obj{"policy": "ask", "baseRevision": physical.Revision}, 200))
	if newOwner.Policy != "ask" || newOwner.Pending != nil || newOwner.Revision <= leaving.Pending.Revision {
		t.Fatal("pending operation survived the ownership change")
	}

}
