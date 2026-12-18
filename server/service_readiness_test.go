package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLiveSessionsSeparateFromLegacyLobbies(t *testing.T) {
	session := func(isPublic, sealed, late, full bool) *match {
		r := &match{room: lobbyView{Game: "garden", Version: 1, Public: isPublic}, config: &sessionConfig{capacity: 2, late: late, tag: "arena"}, sealed: sealed}
		r.players[0] = &seat{addr: &net.UDPAddr{Port: 1234}}
		if full {
			r.players[1] = &seat{}
		} // Reserved seat counts toward capacity.
		return r
	}
	h := &hub{rooms: map[string]*match{
		"public":     session(true, false, false, false),
		"private":    session(false, false, false, false),
		"full":       session(true, false, false, true),
		"sealed":     session(true, true, false, false),
		"late":       session(true, true, true, false),
		"legacy":     {room: lobbyView{Game: "garden", Public: true}},
		"other-game": {room: lobbyView{Game: "other", Public: true}},
	}}
	g := gameUsage{Game: "garden", Services: &gameServices{UsageMonth: "2026-07"}}
	h.liveServices(&g)
	if len(g.Rooms) != 5 || g.Services.JoinablePublicSessionCount != 2 ||
		g.Services.SnapshotAt.IsZero() || g.Services.UsageMonth != "2026-07" {
		t.Fatalf("invalid independent time scopes: %+v %+v", g, g.Services)
	}
	kinds := map[string]int{}
	for _, r := range g.Rooms {
		kinds[r.Kind]++
		if r.Kind != "session" {
			continue
		}
		if r.Public != (r.Tag == "arena") {
			t.Fatal("private tag leaked or public tag missing", r)
		}
		if r.Reserved == 2 && (r.Players != 1 || r.Joinable) {
			t.Fatal("reserved seat counted as available", r)
		}
	}
	if kinds["session"] != 5 || kinds["legacy"] != 0 || kinds["world"] != 0 {
		t.Fatal(kinds)
	}

}

// Optional real PostgreSQL fixture. Use only a newly started local cluster
// listening on loopback with the disposable test role below.
func TestServiceReleaseReadinessOnPostgres(t *testing.T) {
	if os.Getenv("ARCLET_SERVICES_TEST_POSTGRES") != "1" {
		t.Skip("requires disposable local PostgreSQL on port 58477")
	}
	db, err := sql.Open("postgres", "host=127.0.0.1 port=58477 user=arclet_services_fixture dbname=postgres sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	files, err := filepath.Glob("../migrations/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatal("migrations missing", err)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(file, "054_retire_worlds.sql") {
			if _, err := tx.ExecContext(ctx, `
INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES ('OldWorldFixture','a','b','c');
INSERT INTO developer_projects(game,owner_id,title,sdk_manifest,services_revision) VALUES
 ('old-world',1,'Old world','{"world":{"max_players":4},"version":"1.0.0"}',9);
INSERT INTO match_modules(game,version,wasm,capacity) VALUES ('old-world',1,'12345678',4),('still-a-session',1,'12345678',0);
INSERT INTO worlds(game,version,title,state) VALUES ('old-world',1,'Demo',decode(repeat('00',16384),'hex'));
INSERT INTO session_saves(game,owner_id,name,state) VALUES ('still-a-session',1,'slot',decode(repeat('00',16384),'hex'));
`); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := tx.ExecContext(ctx, string(raw)); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if strings.HasSuffix(file, "054_retire_worlds.sql") {
			var passed bool
			if err := tx.QueryRowContext(ctx, `
SELECT to_regclass('worlds') IS NULL
 AND NOT EXISTS(SELECT FROM match_modules WHERE game='old-world')
 AND EXISTS(SELECT FROM match_modules WHERE game='still-a-session')
 AND EXISTS(SELECT FROM session_saves WHERE game='still-a-session' AND name='slot')
 AND EXISTS(SELECT FROM developer_projects WHERE game='old-world' AND services_revision=10 AND sdk_manifest='{"version":"1.0.0"}')
`).Scan(&passed); err != nil || !passed {
				t.Fatal("retirement did not preserve all unrelated data", err)
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM session_saves WHERE game='still-a-session';
              DELETE FROM match_modules WHERE game='still-a-session'; DELETE FROM developer_projects WHERE game='old-world';
              DELETE FROM accounts WHERE nick='OldWorldFixture'; ALTER SEQUENCE accounts_id_seq RESTART WITH 1`); err != nil {
				t.Fatal(err)
			}
		}

	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES
 ('ServiceOwner','x','y','z'),('LegacyMaintainer','x','y','z');
INSERT INTO developer_projects(game,owner_id,title) VALUES('garden',1,'Garden');
INSERT INTO developer_builds(project,sha512,version,bytes,architectures,policy,original_release) VALUES
 ('garden',repeat('1',128),1,1000,'ESP32 + WASM',1392576517,false),
 ('garden',repeat('2',128),2,1000,'ESP32 + WASM',0,true),
 ('garden',repeat('3',128),3,1000,'ESP32 + WASM',1392576517,false),
 ('garden',repeat('4',128),4,1000,'ESP32',1392576515,true),
 ('garden',repeat('5',128),5,1000,'ESP32 + WASM',1392576517,true);
INSERT INTO match_modules(game,version,wasm,rpc) VALUES
 ('garden',1,'12345678',true),('garden',5,'12345678',true);
INSERT INTO session_policy VALUES('garden',1,8,true,false,true,false);
INSERT INTO development_modules VALUES('garden',1,repeat('1',128));
`); err != nil {
		t.Fatal(err)
	}
	type release struct {
		Version               int
		Stage, Kind           string
		Registered, Published bool
		PlayerCreate          bool `json:"player_create"`
		RPC                   *bool
	}
	read := func(dev bool, uid int64) map[int]release {
		t.Helper()
		var raw []byte
		if err := tx.QueryRowContext(ctx, serviceReleasesSQL, "garden", dev, uid).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var rows []release
		if err := json.Unmarshal(raw, &rows); err != nil {
			t.Fatal(err)
		}
		out := map[int]release{}
		for _, row := range rows {
			out[row.Version] = row
		}
		return out
	}
	d := read(true, 1)
	if r := d[1]; !r.Registered || r.Stage != "development" || r.Published || r.RPC == nil || !*r.RPC {
		t.Fatalf("test registration: %+v", r)
	}
	if r := d[3]; r.Registered || r.Stage != "unregistered" || r.RPC != nil {
		t.Fatalf("draft build: %+v", r)
	}
	if r := d[4]; r.Registered || !r.Published || r.Stage != "production" {
		t.Fatalf("published awaiting activation: %+v", r)
	}
	if r := d[5]; r.Kind != "sessions" || r.Registered || !r.Published {
		t.Fatalf("WASM without its required sessions policy is not ready: %+v", r)
	}
	if r := read(false, 2)[2]; r.Registered || r.Kind != "unconfigured" || r.PlayerCreate || r.RPC != nil {
		t.Fatalf("legacy world module appeared active: %+v", r)
	}
	if _, visible := read(false, 2)[3]; visible {
		t.Fatal("unregistered private upload is owner-only")
	}
	digest := strings.Repeat("1", 128)
	if _, err := tx.ExecContext(ctx, "UPDATE match_modules SET wasm=$1 WHERE game='garden' AND version=1", serviceWASMFixture(true, false)); err != nil {
		t.Fatal(err)
	}
	number := 1
	in := request{Game: "garden", Version: &number, Code: digest}
	call := func(who int64, q request, want string, wantErr error) {
		t.Helper()
		var out result
		if err := probeRuntime(ctx, tx, who, q, &out); !errors.Is(err, wantErr) || out.Code != want {
			t.Fatalf("probe result %q, err=%v; want %q / %v", out.Code, err, want, wantErr)
		}
	}
	t.Setenv("ARCLET_ENV", "production")
	call(1, in, "", errDenied)
	t.Setenv("ARCLET_ENV", "development")
	call(2, in, "", errDenied)
	wrong := in
	wrong.Code = strings.Repeat("2", 128)
	call(1, wrong, "", errDenied)
	device := in
	device.Device = "not a web owner"
	call(1, device, "", errDenied)
	call(1, in, "ok", nil)
	var writes int
	if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM game_records)+(SELECT count(*) FROM shared_rpc)+(SELECT count(*) FROM rpc_receipts)`).Scan(&writes); err != nil || writes != 0 {
		t.Fatal("probe touched persistent RPC state", writes, err)
	}

}

func TestRuntimeDiagnosticsAreCategorizedWithoutPayload(t *testing.T) {
	game := "runtime-diagnostic-fixture"
	for _, err := range []error{errRuntimeDeadline, errRuntimeBudget, errRuntimeUnavailable, errRuntimeReply, errors.New("private payload")} {
		reportFailure(game, 42, "rpc", err)
	}
	g := gameUsage{Game: game, Services: &gameServices{}}
	(&hub{}).liveServices(&g)
	if len(g.Errors) != 5 {
		t.Fatal(g.Errors)
	}
	for i, reason := range []string{"execution", "invalid_reply", "module_unavailable", "cpu_budget", "timeout"} {
		if g.Errors[i].Reason != reason || g.Errors[i].Version != 42 {
			t.Fatal(g.Errors)
		}
	}
}
