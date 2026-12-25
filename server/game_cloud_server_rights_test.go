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
	}{
		{"srv-plain", "database", "development", false, nil},
		{"srv-locked", "database", "development", false, deny},
		{"srv-shared", "database", "development", true, deny},
		{"srv-files", "files", "development", true, `{"version":1,"validate":{"file":{"maxBytes":4,"contentTypes":["image/png"]}}}`},
		{"srv-elsewhere", "database", "testers", true, deny},
	} {
		run(`INSERT INTO arclet_game_cloud.cd_collections(environment,game,name,kind,schema_version,shared,access_rules)
 VALUES($1,$2,$3,$4,1,$5,$6::jsonb)`, c.realm, game, c.name, c.kind, c.shared, c.rules)
	}
	run("UPDATE arclet_game_cloud.game_access SET enabled=true,files_enabled=true WHERE environment='development' AND game=$1", game)
	tx, e := db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	blobs, e := clouddata.OpenBlobs(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	d, e := clouddata.NewModuleData("development", game, strings.Repeat("a", 128), 1, func(_ context.Context, r io.Reader) error { _, e := io.Copy(io.Discard, r); return e }, blobs)
	if e != nil {
		t.Fatal(e)
	}
	if e = d.Begin(t.Context(), tx); e != nil {
		t.Fatal(e)
	}
	do := func(op string, want error) clouddata.ModuleResult {
		t.Helper()
		var in clouddata.ModuleOperation
		if e := json.Unmarshal([]byte(op), &in); e != nil {
			t.Fatal(e)
		}
		if in.Kind == "" {
			in.Kind = clouddata.Database
		}
		if string(in.Document) == "null" {
			in.Document = nil
		}
		if in.Operation == "list" {
			in.Size = 32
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
	// One player's private data is bounded, however many documents it takes.
	if _, e = tx.Exec("SAVEPOINT volume"); e != nil {
		t.Fatal(e)
	}
	large := `","document":{"s":"` + strings.Repeat("x", 65000) + `"}}`
	if _, e = tx.Exec(`INSERT INTO arclet_game_cloud.cd_objects(environment,game,name,kind,owner_id,key,schema_version,bytes,document)
 SELECT 'development',$1,'srv-plain','database',2,'v'||i,1,65536,'{}' FROM generate_series(1,1019) i`, game); e != nil {
		t.Fatal(e)
	}
	do(`{"operation":"put","collection":"srv-plain","owner":2,"key":"over`+large, clouddata.ErrQuota)
	do(`{"operation":"put","collection":"srv-plain","owner":2,"key":"v1","document":{"n":1}}`, nil)
	do(`{"operation":"put","collection":"srv-plain","owner":1,"key":"mine`+large, nil)
	// A large game's volume is one value an operator changes.
	for _, v := range []struct {
		bytes any
		want  error
	}{{1000, clouddata.ErrQuota}, {int64(8) << 30, nil}} {
		if _, e = tx.Exec("UPDATE arclet_game_cloud.game_access SET volume=$2 WHERE environment='development' AND game=$1", game, v.bytes); e != nil {
			t.Fatal(e)
		}
		do(`{"operation":"put","collection":"srv-shared","key":"volume`+large, v.want)
	}
	if _, e = tx.Exec("ROLLBACK TO SAVEPOINT volume"); e != nil {
		t.Fatal(e)
	}
	var exact bool
	if e = tx.QueryRow(`SELECT bool_and(c.used_bytes=o.bytes AND c.used_items=o.items) FROM arclet_game_cloud.cd_collections c
 CROSS JOIN LATERAL (SELECT coalesce(sum(bytes),0) AS bytes,count(*) AS items FROM arclet_game_cloud.cd_objects x
 WHERE (x.environment,x.game,x.name,x.kind)=(c.environment,c.game,c.name,c.kind)) o`).Scan(&exact); e != nil || !exact {
		t.Fatalf("collection totals drifted: %v", e)
	}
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
