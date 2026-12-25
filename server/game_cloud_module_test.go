package main

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

// Built from testdata/cloud_module.cpp with the SDK that games use.
//
//go:embed testdata/cloud_module.wasm
var cloudModuleFixture []byte

type fixtureCloudActor struct{ calls int }

func (a *fixtureCloudActor) Execute(_ context.Context, op clouddata.ModuleOperation) (clouddata.ModuleResult, error) {
	a.calls++
	if op.Operation != "put" || op.Collection != "module-only" || op.Key != "round1" || string(op.Document) != `{"score":37}` {
		return clouddata.ModuleResult{}, clouddata.ErrInvalid
	}
	return clouddata.ModuleResult{Revision: 1}, nil
}

func TestCloudModuleMailbox(t *testing.T) {
	actor := &fixtureCloudActor{}
	run := func(method string) ([]byte, error) {
		got, _, err := executeCloudModule(t.Context(), actor, cloudModuleFixture, 1, cloudModuleInvocation{Method: method})
		return got, err
	}
	if got, err := run("award"); err != nil || string(got) != "true" || actor.calls != 1 {
		t.Fatalf("mailbox: %q %v %d", got, err, actor.calls)
	}
	for _, method := range []string{"refuse", "unknown"} {
		if _, err := run(method); !errors.Is(err, errCallRefused) {
			t.Fatalf("%s: %v", method, err)
		}
	}
}

// The SDK client against the real store, then a match that keeps a world.
func verifyServerCode(t *testing.T, db *sql.DB, game string) {
	run := func(q string, args ...any) {
		t.Helper()
		if _, e := db.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	for _, c := range []struct {
		name, kind string
		shared     bool
	}{{"module-own", "database", false}, {"module-world", "files", true}} {
		run(`INSERT INTO arclet_game_cloud.cd_collections(environment,game,name,kind,schema_version,shared,access_rules)
 VALUES('development',$1,$2,$3,1,$4,'{"version":1}')`, game, c.name, c.kind, c.shared)
	}
	run("UPDATE arclet_game_cloud.game_access SET enabled=true,files_enabled=true WHERE environment='development' AND game=$1", game)
	cfg := gameCloudConfig{db: db, filesInspect: func(_ context.Context, r io.Reader) error { _, e := io.Copy(io.Discard, r); return e }}
	blobs, e := clouddata.OpenBlobs(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	cfg.blobs = blobs
	key := serviceBuildKey{Game: game, Environment: realmDevelopment, Version: 1, SHA512: strings.Repeat("d", 128)}
	tx, e := db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	data, e := clouddata.NewModuleData(key.Environment, key.Game, key.SHA512, 1, cfg.filesInspect, cfg.blobs)
	if e != nil {
		t.Fatal(e)
	}
	if e = data.Begin(t.Context(), tx); e != nil {
		t.Fatal(e)
	}
	got, _, e := executeCloudModule(t.Context(), data, cloudModuleFixture, 1, cloudModuleInvocation{Method: "everything", Input: make([]byte, 64)})
	if e != nil || len(got) != 4 || binary.LittleEndian.Uint32(got) != 119 {
		t.Fatalf("SDK client: %v %v", got, e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}

	h, e := beginHub(db, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer h.shutdown()
	read := func(starts int) bool {
		var ok bool
		e := db.QueryRow(`SELECT EXISTS(SELECT FROM arclet_game_cloud.cd_objects WHERE environment='development' AND game=$1
 AND name='module-only' AND key='world' AND (document->>'starts')::int=$2)`, game, starts).Scan(&ok)
		if e != nil {
			t.Fatal(e)
		}
		return ok
	}
	start := func(k serviceBuildKey, private bool) *match {
		vm, e := newVM(cloudModuleFixture)
		if e != nil {
			t.Fatal(e)
		}
		vm.persistent = true
		if e = vm.hook("arc_init", 2); e != nil {
			t.Fatal(e)
		}
		r := &match{serviceBuild: k, privateMatch: private, config: &sessionConfig{tag: "world", mode: "wasm", capacity: 2}, sealed: true, machine: vm, queue: make(chan packet, 4),
			room: lobbyView{Code: secret(6), Game: game, Version: 1}, instance: &liveInstance{persistent: true, lastOccupied: time.Now(), stop: make(chan struct{}, 1), done: make(chan struct{})}}
		h.mu.Lock()
		h.rooms[r.room.Code] = r
		h.mu.Unlock()
		h.active.Add(1)
		go h.run(r)
		return r
	}
	stop := func(r *match) {
		r.instance.stop <- struct{}{}
		select {
		case <-r.instance.done:
		case <-time.After(5 * time.Second):
			t.Fatal("match did not stop")
		}
	}
	// Without a mounted service, and in an unverified private session, a match
	// runs but reaches no data.
	stop(start(key, false))
	h.cloud.Store(&cfg)
	stop(start(serviceBuildKey{}, true))
	if read(1) {
		t.Fatal("match wrote without access")
	}
	for starts := 1; starts <= 3; starts++ {
		r := start(key, false)
		for wait := time.Now(); !read(starts); time.Sleep(10 * time.Millisecond) {
			if time.Since(wait) > 5*time.Second {
				t.Fatalf("world did not load for start %d", starts)
			}
		}
		stop(r) // saves the world that the next start loads
	}
}
