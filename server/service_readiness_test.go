package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestLiveSessionsSeparateFromLegacyLobbies(t *testing.T) {
	session := func(isPublic, sealed, late, full bool) *match {
		r := &match{room: lobbyView{Game: "garden", Version: 1, Public: isPublic}, config: &sessionConfig{capacity: 2, late: late}, sealed: sealed}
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
		"world":      {room: lobbyView{Game: "garden", Public: true}, world: 1},
		"other-game": {room: lobbyView{Game: "other", Public: true}},
	}}
	g := gameUsage{Game: "garden", Services: &gameServices{LegacyPublicLobbyCount: 3, UsageMonth: "2026-07"}}
	h.liveServices(&g)
	if len(g.Rooms) != 7 || g.Services.JoinablePublicSessionCount != 2 ||
		g.Services.LegacyPublicLobbyCount != 3 || g.Services.SnapshotAt.IsZero() || g.Services.UsageMonth != "2026-07" {
		t.Fatalf("invalid independent time scopes: %+v %+v", g, g.Services)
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
		if _, err := tx.ExecContext(ctx, string(raw)); err != nil {
			t.Fatalf("%s: %v", file, err)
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
INSERT INTO match_modules(game,version,wasm,capacity,player_servers,rpc) VALUES
 ('garden',1,'12345678',0,false,true),('garden',2,'12345678',8,true,false),
 ('garden',5,'12345678',0,false,true);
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
	if r := read(false, 2)[2]; !r.Registered || r.Stage != "production" || r.Kind != "world" || !r.PlayerCreate || r.RPC == nil || *r.RPC {
		t.Fatalf("registered production world: %+v", r)
	}
	if _, visible := read(false, 2)[3]; visible {
		t.Fatal("unregistered private upload is owner-only")
	}
}
