package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha512"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestStudioDevelopment(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_SERVICES") != "1" {
		t.Skip("requires isolated PostgreSQL")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin, dsn := isolatedLoopbackDSN(t)
	_, err := admin.Exec("CREATE DATABASE arclet")
	must(err)
	db, err := sql.Open("postgres", strings.Replace(dsn, "dbname=postgres", "dbname=arclet", 1))
	must(err)
	defer db.Close()
	must(migrateFrom(t.Context(), db, "../migrations"))
	exec := func(q string, args ...any) { t.Helper(); _, err := db.Exec(q, args...); must(err) }
	schema, err := os.ReadFile("../schema/game_cloud_data.sql")
	must(err)
	exec(string(schema))
	const game = "database-demo"
	v, zero, job := 256, 0, int64(0)
	exec("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES ('GardenAuthor','a','b','c'),('GardenTester','d','e','f')")
	exec("INSERT INTO developer_projects(game,owner_id,title) VALUES($1,1,'Cloud Test')", game)
	owner, guest, device, session := secret(32), secret(32), secret(32), secret(32)
	exec("INSERT INTO developer_cli_tokens(digest,account_id) VALUES($1,1),($2,2)", digest(owner), digest(guest))
	exec("INSERT INTO consoles(device,owner_id) VALUES($1,2)", digest(device))
	exec("INSERT INTO profile_links(device,slot,account_id) VALUES($1,0,2)", digest(device))
	exec("INSERT INTO sessions(digest,account_id,device,slot,expires) VALUES($1,2,$2,0,now()+interval '1 hour')", digest(session), digest(device))
	blob := compatibilityFixture(true, func(b []byte) {
		id := b[fxManifest+abiIDAt : fxManifest+abiIDAt+28]
		clear(id)
		copy(id, game)
		le.PutUint32(b[fxManifest+8:], uint32(v))
		le.PutUint32(b[fxPermits:], 2)
	})
	if file := os.Getenv("ARCLET_GAME_CLOUD_NATIVE_ARC"); file != "" {
		blob, err = os.ReadFile(file)
		must(err)
	}
	pkg, err := inspectBuiltPackageForTest(game, blob)
	must(err)
	comp, err := json.Marshal(pkg.compatibility)
	must(err)
	hash := fmt.Sprintf("%x", sha512.Sum512(blob))
	exec("INSERT INTO developer_builds(project,sha512,version,bytes,architectures,policy,original_release,compatibility) VALUES($1,$2,$3,$4,$5,0,false,$6)", game, hash, pkg.version, len(blob), pkg.arches, string(comp))
	var mux http.ServeMux
	srv := httptest.NewTLSServer(&mux)
	defer srv.Close()
	cfg := gameCloudConfig{db: db, host: strings.TrimPrefix(srv.URL, "https://"), signer: make(ed25519.PublicKey, 32),
		catalog:      func(context.Context, string) (catalogGame, error) { return catalogGame{}, errDenied },
		filesInspect: func(context.Context, io.Reader) error { return errDenied }}
	must(mountGameCloud(&mux, cfg))
	call := func(method, path, token, body, rev string, want int) []byte {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, strings.NewReader(body))
		must(err)
		r.Header.Set("Authorization", "Bearer "+token)
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if rev != "" {
			r.Header.Set("Arclet-Revision", rev)
			r.Header.Set("Arclet-Schema", "1")
		}
		res, err := srv.Client().Do(r)
		must(err)
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		must(err)
		if res.StatusCode != want {
			t.Fatalf("%s %s got %d want %d", method, path, res.StatusCode, want)
		}
		return data
	}
	control := func(token, realm, action, name string, want int) {
		t.Helper()
		body, err := json.Marshal(gameCloudOwnerAction{Environment: realm, Action: action, Name: name})
		must(err)
		call("POST", strings.Replace(gameCloudOwnerPath, "{game}", game, 1), token, string(body), "", want)
	}
	launch := func(req gameCloudLaunch, want int) string {
		t.Helper()
		body, err := json.Marshal(req)
		must(err)
		data := call("POST", gameCloudLaunchPath, session, string(body), "", want)
		if want != 200 {
			return ""
		}
		var out struct{ Credential string }
		must(json.Unmarshal(data, &out))
		return out.Credential
	}
	const dev = "development"
	const nick = "GardenTester"
	control(owner, dev, "enable", "", 200)
	exec("INSERT INTO arclet_game_cloud.cd_collections(environment,game,name,kind,schema_version) VALUES('development',$1,'inventory','database',1)", game)
	req := gameCloudLaunch{Game: game, Version: &v, Device: device, Slot: &zero, Job: &job, SHA512: hash, Developer: true}
	launch(req, 403)
	mode := func(on, allowed bool) {
		t.Helper()
		exec("UPDATE consoles SET developer_mode=$1,developer_allowed=$2", on, allowed)
	}
	mode(true, true)
	control(guest, dev, "grant-player", nick, 403)
	for _, env := range []string{"testers", "production"} {
		control(owner, env, "grant-player", nick, 400)
	}
	control(owner, dev, "grant-player", nick, 200)
	bad := req
	bad.SHA512 = strings.Repeat("a", 128)
	launch(bad, 403)
	bad = req
	other := v + 1
	bad.Version = &other
	launch(bad, 403)
	bad = req
	bad.Developer = false
	launch(bad, 403)
	otherJob := int64(1)
	bad.Job = &otherJob
	launch(bad, 403)
	lease := launch(req, 200)
	key := gameCloudDBPath + "inventory/slot1"
	call("GET", key, lease, "", "", 404)
	call("PUT", key, lease, `{"d":7}`, "0", 204)
	call("GET", key, lease, "", "", 200)
	call("PUT", key, lease, `{"d":8}`, "0", 409)
	// Both the mode on the console and its owner's trust are read on every request.
	for _, state := range [][2]bool{{false, true}, {true, false}} {
		mode(state[0], state[1])
		call("GET", key, lease, "", "", 403)
		launch(req, 403)
	}
	mode(true, true)
	call("GET", key, lease, "", "", 200)
	control(owner, dev, "revoke-player", nick, 200)
	call("GET", key, lease, "", "", 403)
	launch(req, 403)
	control(owner, dev, "grant-player", nick, 200)
	call("GET", key, lease, "", "", 403)
	call("GET", key, launch(req, 200), "", "", 200)

	// Test players of the owner need no account and no grant, in Development only.
	players := testPlayers(db)
	mux.Handle("POST /players/{number}", players)
	mux.Handle("DELETE /players/{number}", players)
	virtual := secret(32)
	sign := func(token, number string, slot, want int) string {
		t.Helper()
		data := call("POST", "/players/"+number, token, fmt.Sprintf(`{"device":"%x","slot":%d}`, digest(virtual), slot), "", want)
		var out struct{ Token, Nick string }
		if want == 200 {
			must(json.Unmarshal(data, &out))
			if !strings.HasPrefix(out.Nick, "Player"+number+"_") {
				t.Fatalf("unexpected nick %q", out.Nick)
			}
		}
		return out.Token
	}
	call("POST", "/players/1", secret(32), `{}`, "", 401)
	sign(owner, "5", 0, 404)
	req.Device = virtual
	session = sign(owner, "1", 0, 200)
	key = gameCloudDBPath + "inventory/slot1"
	lease = launch(req, 200)
	call("GET", key, lease, "", "", 404) // not the data of GardenTester
	call("PUT", key, lease, `{"d":1}`, "0", 204)
	mode(true, false)
	call("GET", key, lease, "", "", 403)
	mode(true, true)
	bad = req
	bad.Developer = false
	launch(bad, 403)
	first := session
	session = sign(owner, "2", 0, 200) // the console changes hands, and the first key ends
	call("GET", key, launch(req, 200), "", "", 404)
	session = first
	launch(req, 403)
	session = sign(owner, "1", 0, 200)
	call("GET", key, launch(req, 200), "", "", 200)
	sign(guest, "1", 0, 409) // somebody else's console
	lookup := func(q string, args ...any) (n int) { t.Helper(); must(db.QueryRow(q, args...).Scan(&n)); return }
	uid := lookup("SELECT account_id FROM developer_test_players WHERE owner_id=1 AND number=1")
	var playerNick string
	must(db.QueryRow("SELECT nick FROM accounts WHERE id=$1", uid).Scan(&playerNick))
	do := func(op string, in request) error {
		tx, err := db.Begin()
		must(err)
		defer tx.Rollback()
		in.Device, in.Token = virtual, session
		return action(t.Context(), tx, op, in, &result{})
	}
	must(do("me", request{}))
	must(do("sync", request{Action: "home"}))
	for _, op := range []string{"social", "enqueue", "links", "package", "lobby"} {
		if err := do(op, request{Action: "friends"}); !errors.Is(err, errDenied) {
			t.Fatalf("%s of a test player: %v", op, err)
		}
	}
	tx, err := db.Begin()
	must(err)
	if err = social(t.Context(), tx, 2, request{Action: "request", Nick: playerNick}, &result{}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("a test player was found by nick: %v", err)
	}
	must(tx.Rollback())
	call("DELETE", "/players/1", owner, "", "", 204)
	launch(req, 403)
	session = sign(owner, "1", 0, 200)
	call("GET", key, launch(req, 200), "", "", 404)
	if n := lookup("SELECT count(*) FROM developer_test_players"); n != 2 {
		t.Fatalf("%d test players", n)
	}
	// A person's profile on the console is never replaced.
	exec("INSERT INTO profile_links(device,slot,account_id) VALUES($1,1,1)", digest(virtual))
	sign(owner, "2", 1, 409)
}
