package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

// Game server code ignores the rules that bind players, reaches every player's
// data, and still cannot leave its own game and environment.
func verifyModuleData(t *testing.T, db *sql.DB, game string) {
	run := func(q string, args ...any) {
		t.Helper()
		if _, e := db.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	const deny = `{"version":1,"validate":{"fields":{"only":{"type":"integer","required":true}}}}`
	for _, c := range []struct {
		name, kind, realm string
		shared            bool
		rules             any
		limits            [3]int
	}{
		{"srv-plain", "database", "development", false, nil, [3]int{256, 64 << 20, 1024}},
		{"srv-locked", "database", "development", false, deny, [3]int{256, 64 << 20, 1024}},
		{"srv-shared", "database", "development", true, deny, [3]int{256, 64 << 20, 1024}},
		{"srv-files", "files", "development", true, `{"version":1,"validate":{"file":{"maxBytes":4,"contentTypes":["image/png"]}}}`, [3]int{8, 64 << 20, 64}},
		{"srv-elsewhere", "database", "testers", true, deny, [3]int{256, 64 << 20, 1024}},
	} {
		run(`INSERT INTO arclet_game_cloud.cd_collections(environment,game,name,kind,schema_version,shared,access_rules,owner_limit,byte_limit,item_limit)
 VALUES($1,$2,$3,$4,1,$5,$6::jsonb,$7,$8,$9)`, c.realm, game, c.name, c.kind, c.shared, c.rules, c.limits[0], c.limits[1], c.limits[2])
	}
	run("UPDATE arclet_game_cloud.game_access SET enabled=true,files_enabled=true WHERE environment='development' AND game=$1", game)
	tx, e := db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	launch := clouddata.Launch{Scope: clouddata.Scope{Environment: "development", Game: game, BuildSHA512: strings.Repeat("a", 128),
		Version: 1, AccountID: 1, Device: "fixture", Expires: time.Now().Add(time.Minute), CanDatabase: true}, Binding: [32]byte{1}}
	d, e := clouddata.NewModuleData(t.Context(), tx, launch, func(_ context.Context, r io.Reader) error { _, e := io.Copy(io.Discard, r); return e })
	if e != nil {
		t.Fatal(e)
	}
	do := func(op string, want error) clouddata.ModuleResult {
		t.Helper()
		var in clouddata.ModuleOperation
		if e := json.Unmarshal([]byte(op), &in); e != nil {
			t.Fatal(e)
		}
		out, e := d.Execute(t.Context(), in)
		if !errors.Is(e, want) {
			t.Fatalf("%s: %v, want %v", op, e, want)
		}
		return out
	}
	for _, c := range []string{"srv-plain", "srv-locked", "srv-shared"} {
		first := do(`{"operation":"put","collection":"`+c+`","key":"a","document":{"n":1}}`, nil)
		second := do(`{"operation":"put","collection":"`+c+`","key":"a","document":{"n":2}}`, nil)
		if first.Revision == second.Revision {
			t.Fatal("overwrite kept the revision")
		}
		do(`{"operation":"put","collection":"`+c+`","key":"a","revision":0,"document":{"n":3}}`, clouddata.ErrConflict)
		if got := do(`{"operation":"get","collection":"`+c+`","key":"a"}`, nil); string(got.Document) != `{"n": 2}` || got.Revision != second.Revision {
			t.Fatalf("read back %+v", got)
		}
	}
	// Another player's private data, listed a page at a time.
	do(`{"operation":"put","collection":"srv-plain","owner":2,"key":"a","document":{"n":7}}`, nil)
	do(`{"operation":"put","collection":"srv-plain","owner":999999,"key":"a","document":{"n":7}}`, clouddata.ErrMissing)
	for i := 0; i < 40; i++ {
		do(`{"operation":"put","collection":"srv-plain","owner":2,"key":"k`+string(rune('A'+i%26))+string(rune('a'+i/26))+`","document":{"n":7}}`, nil)
	}
	total, owner, after := 0, int64(0), ""
	for {
		q, _ := json.Marshal(clouddata.ModuleOperation{Operation: "list", Collection: "srv-plain", All: true, Owner: owner, After: after})
		page := do(string(q), nil)
		total += len(page.Items)
		if !page.More {
			break
		}
		last := page.Items[len(page.Items)-1]
		owner, after = last.Owner, last.Key
	}
	if total != 42 {
		t.Fatalf("listed %d of 42", total)
	}
	if own := do(`{"operation":"list","collection":"srv-plain"}`, nil); len(own.Items) != 1 || own.Items[0].Owner != 1 {
		t.Fatalf("own list %+v", own)
	}
	do(`{"operation":"list","collection":"srv-shared","all":true}`, clouddata.ErrInvalid)
	do(`{"operation":"get","collection":"srv-elsewhere","key":"a"}`, clouddata.ErrMissing)
	do(`{"operation":"get","collection":"srv-shared","key":"none"}`, clouddata.ErrMissing)
	do(`{"operation":"delete","collection":"srv-shared","key":"none"}`, clouddata.ErrMissing)
	do(`{"operation":"delete","collection":"srv-plain","owner":2,"key":"a"}`, nil)
	// JSON that PostgreSQL refuses must not end the call's transaction.
	do(`{"operation":"put","collection":"srv-plain","key":"nul","document":{"n":"\u0000"}}`, clouddata.ErrInvalid)

	body := bytes.Repeat([]byte("0123456789abcdef-"), 3000)
	for off := 0; off < len(body); off += 20000 {
		end := min(off+20000, len(body))
		q, _ := json.Marshal(clouddata.ModuleOperation{Operation: "put", Kind: clouddata.Files, Collection: "srv-files", Key: "map", Data: body[off:end], More: end < len(body)})
		do(string(q), nil)
	}
	var back []byte
	var rev *int64
	for {
		q, _ := json.Marshal(clouddata.ModuleOperation{Operation: "get", Kind: clouddata.Files, Collection: "srv-files", Key: "map", Offset: len(back), Size: 10007, Revision: rev})
		part := do(string(q), nil)
		if len(part.Data) == 0 {
			break
		}
		back, rev = append(back, part.Data...), &part.Revision
	}
	if !bytes.Equal(back, body) {
		t.Fatal("file differs after parts")
	}
	do(`{"operation":"get","kind":"files","collection":"srv-files","key":"map","size":10,"revision":1}`, clouddata.ErrConflict)
	do(`{"operation":"delete","kind":"files","collection":"srv-files","key":"map"}`, nil)
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}

	// Saved rules lose isServer without any change for players.
	run("UPDATE arclet_game_cloud.cd_collections SET access_rules=$2::jsonb WHERE game=$1 AND name='srv-locked'", game,
		`{"version":1,"read":{"or":["isServer","isOwner"]},"create":"isServer","validate":{"fields":{"isServer":{"type":"boolean"}}}}`)
	patch, e := os.ReadFile("../migrations/074_rules_without_server.sql")
	if e != nil {
		t.Fatal(e)
	}
	run(string(patch))
	run(string(patch))
	var rules string
	var revision int
	if e = db.QueryRow("SELECT access_rules::text,rules_revision FROM arclet_game_cloud.cd_collections WHERE game=$1 AND name='srv-locked'", game).Scan(&rules, &revision); e != nil {
		t.Fatal(e)
	}
	if _, e = clouddata.CompileRules([]byte(rules)); e != nil || revision != 1 || !strings.Contains(rules, `"isServer": {"type"`) || !strings.Contains(rules, `"create": false`) {
		t.Fatalf("migrated rules %d %v %s", revision, e, rules)
	}
}
