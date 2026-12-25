package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"
)

func verifyScopedRuntimeConsumer(t *testing.T, db *sql.DB, signer ed25519.PublicKey, store, dev, test serviceLaunchRequest) {
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	proof := func(in serviceLaunchRequest) serviceLaunch {
		t.Helper()
		tx, e := db.BeginTx(ctx, nil)
		must(e)
		defer tx.Rollback()
		l, e := resolveServiceLaunch(ctx, tx, in, signer)
		must(e)
		must(tx.Commit())
		return l
	}
	h, e := beginHub(db, 0)
	must(e)
	defer h.shutdown()
	if !h.startRuntimeManager(ctx) {
		t.Fatal("worker already in use")
	}
	owner, tester, devel := proof(store), proof(test), proof(dev)
	store2 := store
	store2.Token, store2.Device = test.Token, test.Device
	other := proof(store2)
	// Same-version historical bytes are deliberately not bootable. If any
	// scoped loader consults that registry, all otherwise valid admissions fail.
	var old []byte
	must(db.QueryRow("SELECT wasm FROM match_modules WHERE game=$1 AND version=$2", owner.Build.Game, owner.Build.Version).Scan(&old))
	_, e = db.Exec("UPDATE match_modules SET wasm=$3 WHERE game=$1 AND version=$2", owner.Build.Game, owner.Build.Version, []byte("not-WASM"))
	must(e)
	defer func() {
		_, e := db.Exec("UPDATE match_modules SET wasm=$3 WHERE game=$1 AND version=$2", owner.Build.Game, owner.Build.Version, old)
		must(e)
	}()
	admin := func(k serviceBuildKey, in instanceAdminInput) (map[string]any, error) {
		h.creation.Lock()
		defer h.creation.Unlock()
		in.Environment = k.Environment
		return h.scopedRuntimeAdmin(ctx, k.Game, in)
	}
	configure := func(k serviceBuildKey) {
		_, e := admin(k, instanceAdminInput{Action: "configure", Spec: &instanceSpec{BuildSHA512: k.SHA512, Template: "pilot", Version: k.Version, Seats: 2, Limit: 2, AllowPlayers: true, Autostart: true, IdleSeconds: 120}})
		must(e)
	}
	for _, l := range []serviceLaunch{owner, tester, devel} {
		configure(l.Build)
	}
	dispatch := h.gameServicesDispatch("localhost", h.local.socket.LocalAddr().(*net.UDPAddr).Port, nil, h.scopedInstanceRequest)
	req := func(l serviceLaunch, action, key, code string) (result, error) {
		return dispatch(ctx, l, request{Game: l.Build.Game, Version: &l.Build.Version, Action: action, Text: "pilot", Detail: key, Code: code})
	}
	prep, e := req(owner, "instancePrepare", "hangar", "")
	must(e)
	if prep.Instance == nil || prep.Ticket != "" {
		t.Fatal("prepare")
	}
	a, e := req(owner, "instanceJoin", "hangar", "")
	must(e)
	b, e := req(other, "instanceJoin", "hangar", "")
	must(e)
	c, e := req(tester, "instanceJoin", "hangar", "")
	must(e)
	d, e := req(devel, "instanceJoin", "hangar", "")
	must(e)
	if a.Code != b.Code || b.Ticket == a.Ticket || a.Code == c.Code || c.Code == d.Code || a.Instance.ID != prep.Instance.ID || a.Instance.ID == c.Instance.ID {
		t.Fatal("shared or split incorrect lane")
	}
	if again, e := req(owner, "instanceJoin", "hangar", ""); e != nil || again.Ticket != a.Ticket {
		t.Fatal("retry changed ticket", e)
	}
	open := func() *net.UDPConn {
		conn, e := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: h.local.socket.LocalAddr().(*net.UDPAddr).Port})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	ping := func(conn *net.UDPConn, ticket string, seq uint32) bool {
		k, e := hex.DecodeString(ticket)
		if e != nil || len(k) != 32 {
			t.Fatal("invalid ticket", e)
		}
		id := sha512.Sum512(k)
		var b [31]byte
		copy(b[:8], id[:8])
		le.PutUint32(b[8:], seq)
		b[12] = 1
		copy(b[15:], tag(k, b[:15]))
		conn.SetDeadline(time.Now().Add(time.Second))
		if _, e = conn.Write(b[:]); e != nil {
			return false
		}
		var reply [128]byte
		for {
			n, e := conn.Read(reply[:])
			if e != nil {
				return false
			}
			if n == 36 && reply[12] == 129 && bytes.Equal(reply[:8], id[:8]) && reply[19] == 1 {
				return true
			}
		}
	}

	ap, bp, cp := open(), open(), open()
	if !ping(ap, a.Ticket, 1) || !ping(bp, b.Ticket, 1) || !ping(cp, c.Ticket, 1) {
		t.Fatal("live UDP handshake failed")
	}
	// Tiny WASM calls can take less than a CPU timer tick. Add an exact
	// metering sample to test the nanosecond conversion and realm separation.
	h.runtimeUsage.record(tester.Build, 0, consumption{cpu: int64(17 * time.Second)})
	must(h.runtimeUsage.flush(db))
	for _, expected := range []struct {
		l    serviceLaunch
		peak int64
	}{{owner, 2}, {tester, 1}, {devel, 0}} {
		tx, e := db.BeginTx(ctx, nil)
		must(e)
		g := gameUsage{Game: expected.l.Build.Game, Realm: expected.l.Build.Environment}
		now := time.Now().UTC()
		e = loadScopedRuntimeUsage(ctx, tx, &g, monthStart(now), now)
		must(e)
		must(tx.Commit())
		if g.Peak != expected.peak || g.Calls < 1 || (g.ComputeSeconds >= 17) != (g.Realm == realmTesters) || g.Peak > 0 && (g.Ingress == 0 || g.Egress == 0) {
			t.Fatalf("realm metrics %s peak=%dcalls=%d in=%d out=%d", g.Realm, g.Peak, g.Calls, g.Ingress, g.Egress)
		}
		var peak int64
		must(db.QueryRow("SELECT max(peak) FROM scoped_runtime_usage WHERE game=$1 AND environment=$2 AND build_sha512=$3", g.Game, g.Realm, expected.l.Build.SHA512).Scan(&peak))
		if peak != expected.peak {
			t.Fatal("exact build metrics")
		}
	}
	for _, l := range []serviceLaunch{owner, tester, devel} {
		res, e := admin(l.Build, instanceAdminInput{Action: "list"})
		must(e)
		rows := res["instances"].([]instanceRecord)
		if len(rows) != 1 || rows[0].BuildSHA512 != l.Build.SHA512 || rows[0].State != "ready" {
			t.Fatalf("bad scoped inventory: %+v", rows)
		}
	}
	if _, e = req(tester, "instanceTransfer", "outpost", a.Code); e == nil {
		t.Fatal("transfer crossed realm")
	}
	target, e := req(owner, "instanceTransfer", "outpost", a.Code)
	must(e)
	if target.Code == a.Code || !ping(open(), target.Ticket, 1) || !ping(ap, a.Ticket, 2) {
		t.Fatal("transfer did not preserve original socket")
	}
	wrong := devel
	wrong.Build.SHA512 = strings.Repeat("a", 128)
	if _, e = req(wrong, "instanceJoin", "hangar", ""); e == nil {
		t.Fatal("forged digest accepted")
	}
	if _, e = admin(tester.Build, instanceAdminInput{Action: "stop", ID: a.Instance.ID}); e == nil {
		t.Fatal("stop crossed realm")
	}
	if _, e = admin(tester.Build, instanceAdminInput{Action: "events", ID: a.Instance.ID}); e == nil {
		t.Fatal("events crossed realm")
	}
	for _, action := range []string{"stop", "restart", "stop", "retire"} {
		_, e = admin(devel.Build, instanceAdminInput{Action: action, ID: d.Instance.ID})
		must(e)
	}
	// Another registered release of the same version still has a separate
	// template and key, despite sharing the production realm and account.
	// This fixture represents a second already-verified catalog registration.
	secondK := owner.Build
	secondK.SHA512 = strings.Repeat("3", 128)
	tx, e := db.BeginTx(ctx, nil)
	must(e)
	must(recordServiceBuild(ctx, tx, serviceBuild{Key: secondK, Capacity: 2, WASM: instanceWASM()}))
	_, e = tx.ExecContext(ctx, `INSERT INTO service_store_packages(game,version,build_sha512,served_sha512)VALUES($1,$2,$3,$3)`, secondK.Game, secondK.Version, secondK.SHA512)
	must(e)
	must(tx.Commit())
	secondReq := store
	secondReq.Hash = secondK.SHA512
	secondL := proof(secondReq)
	if _, e = req(secondL, "instanceJoin", "hangar", ""); e == nil {
		t.Fatal("borrowed same-version template from another digest")
	}
	configure(secondL.Build)
	secondRoom, e := req(secondL, "instanceJoin", "hangar", "")
	must(e)
	if secondRoom.Instance.ID == a.Instance.ID || secondRoom.Code == a.Code || !ping(open(), secondRoom.Ticket, 1) {
		t.Fatal("different digest used same VM")
	}
	if _, e = req(secondL, "instanceTransfer", "outpost", a.Code); e == nil {
		t.Fatal("accepted transfer from other digest")
	}
	_, e = db.Exec("UPDATE commands SET expires=now()-interval '1 second' WHERE id=$1", tester.Job)
	must(e)
	if _, e = req(tester, "instanceJoin", "hangar", ""); e == nil {
		t.Fatal("expired job obtained a ticket")
	}
	_, e = db.Exec("UPDATE commands SET expires=now()+interval '10 minutes' WHERE id=$1", tester.Job)
	must(e)
	_, e = db.Exec("DELETE FROM developer_testers WHERE project=$1 AND account_id=$2", tester.Build.Game, tester.AccountID)
	must(e)
	if _, e = req(tester, "instanceJoin", "hangar", ""); e == nil {
		t.Fatal("revoked tester reused seat")
	}
	_, e = db.Exec("INSERT INTO developer_testers(project,account_id) VALUES($1,$2)", tester.Build.Game, tester.AccountID)
	must(e)
	report, e := admin(owner.Build, instanceAdminInput{Action: "events", ID: a.Instance.ID})
	must(e)
	raw, _ := json.Marshal(report)
	if !bytes.Contains(raw, []byte("started")) {
		t.Fatal("missing lifecycle")
	}
}
