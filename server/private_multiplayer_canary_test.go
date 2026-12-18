package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

// Use the complete CI package and issue a real detached Testers permit with
// a disposable key. Never seed the module or policy directly in this test.
func verifyPrivateMultiplayerCanary(t *testing.T, db *sql.DB) {
	t.Helper()
	const game = "multiplayer-canary"
	t.Setenv("ARCLET_ENV", "development")
	t.Setenv("MATCH_HOST", "127.0.0.1")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	sqlRun := func(q string, v ...any) {
		t.Helper()
		_, err := db.Exec(q, v...)
		must(err)
	}
	blob, err := os.ReadFile(os.Getenv("ARCLET_PRIVATE_CANARY_PACKAGE"))
	must(err)
	pkg, err := inspectDeveloperPackage(game, blob)
	must(err)
	if pkg.policy&4 == 0 {
		t.Fatal("canary does not contain a WASM Sessions policy")
	}
	hash := fmt.Sprintf("%x", sha512.Sum512(blob))
	seed := randBytesForServiceFixture()
	t.Setenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY", hex.EncodeToString(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)))
	permit, start, end, err := issueTestPermit(seed, game, hash, time.Now().Add(-time.Minute))
	must(err)
	sqlRun(`INSERT INTO developer_projects(game,owner_id,title) VALUES($1,1,'Multiplayer Canary')`, game)
	sqlRun(`INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES ('CanarySecond','a','b','c'),('CanaryOutsider','d','e','f')`)
	sqlRun(`INSERT INTO developer_builds(project,version,bytes,architectures,sha512,policy,test_permit,test_signed_at,test_expires_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, game, pkg.version, len(blob), pkg.arches, hash, pkg.policy, permit, start, end)
	ownerToken := secret(32)
	sqlRun(`INSERT INTO sessions(digest,account_id,expires) VALUES($1,1,now()+interval '1 hour')`, digest(ownerToken))
	port := 0
	if os.Getenv("ARCLET_PRIVATE_CANARY_SIM") != "" {
		port = 8788
	}
	h, err := beginHub(db, port)
	must(err)
	defer h.shutdown()
	if !h.startRuntimeManager(t.Context()) {
		t.Fatal("runtime worker not ready")
	}
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identity(db, h))
	mux.Handle("POST /api/v1/services/{service}", identity(db, h))
	mux.HandleFunc("POST /api/v1/developer/runtime/{game}", h.runtimeAdmin)
	mux.Handle("POST /api/v1/developer/matchmaking/{game}", queueSettings(db))
	call := func(path string, body any, cookie, bearer string, code int) result {
		t.Helper()
		b, err := json.Marshal(body)
		must(err)
		r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s: got %d want %d: %s", path, w.Code, code, w.Body.String())
		}
		var out result
		if w.Body.Len() > 0 {
			must(json.Unmarshal(w.Body.Bytes(), &out))
		}
		return out
	}
	actor := func(uid int) request {
		t.Helper()
		dev, sess := secret(32), secret(32)
		sqlRun(`INSERT INTO consoles(device,owner_id) VALUES($1,$2)`, digest(dev), uid)
		sqlRun(`INSERT INTO profile_links(device,slot,account_id) VALUES($1,0,$2)`, digest(dev), uid)
		sqlRun(`INSERT INTO sessions(digest,device,slot,account_id,expires) VALUES($1,$2,0,$3,now()+interval '1 hour')`, digest(sess), digest(dev), uid)
		return request{Game: game, Version: &pkg.version, Device: dev, Token: sess, ServiceBuild: hash}
	}
	a, b, other := actor(2), actor(3), actor(4)
	devPath := "/api/v1/id/developer"
	for _, nick := range []string{"GardenTester", "CanarySecond"} {
		call(devPath, request{Game: game, Action: "invite", Text: nick}, ownerToken, "", 200)
	}
	call(devPath, request{Game: game, Action: "publishTestBuild", Code: hash}, ownerToken, "", 200)
	const preflight = "/api/v1/services/preflight"
	call(preflight, a, "", "", 401)
	reg := request{Game: game, Code: hash, Action: "activateTest"}
	activate := func(uid int64, data []byte) error {
		t.Helper()
		tx, err := db.Begin()
		must(err)
		defer tx.Rollback()
		if err = activateTest(t.Context(), tx, uid, reg, func(_ context.Context, id, code string) ([]byte, error) {
			if id != game || code != hash {
				t.Fatal("incorrect private package requested")
			}
			return data, nil
		}); err != nil {
			return err
		}
		return tx.Commit()
	}
	t.Setenv("ARCLET_ENV", "production")
	if err = activate(1, blob); !errors.Is(err, errDenied) {
		t.Fatalf("Production activation: %v", err)
	}
	t.Setenv("ARCLET_ENV", "development")
	if err = activate(2, blob); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("non-owner activation: %v", err)
	}
	bad := bytes.Clone(blob)
	bad[len(bad)-1] ^= 1
	if err = activate(1, bad); !errors.Is(err, errConflict) {
		t.Fatalf("modified artifact: %v", err)
	}
	must(activate(1, blob))
	for _, player := range []request{a, b} {
		call(preflight, player, "", "", 200)
	}
	call(preflight, other, "", "", 401)
	wrongBuild := a
	wrongBuild.ServiceBuild = fmt.Sprintf("%0128x", 42)
	call(preflight, wrongBuild, "", "", 401)
	cli := secret(32)
	sqlRun(`INSERT INTO developer_cli_tokens(digest,account_id) VALUES($1,1)`, digest(cli))
	spec := instanceSpec{Template: "pilot", Version: pkg.version, Seats: 2, Limit: 4, AllowPlayers: true, Autostart: true, IdleSeconds: 120}
	call("/api/v1/developer/runtime/"+game, instanceAdminInput{Action: "configure", Spec: &spec}, "", cli, 200)
	// Queue configuration is intentionally explicit, never granted by sharing.
	call("/api/v1/developer/matchmaking/"+game, map[string]any{
		"version": pkg.version, "transport": "wasm", "seats": 2, "enabled": true,
	}, ownerToken, "", 204)
	const lobby = "/api/v1/id/lobby"
	other.Action = "queueJoin"
	other.ServiceBuild = "" // Normal Development Studio lobby requests have no scoped envelope.
	call(lobby, other, "", "", 401)
	if os.Getenv("ARCLET_PRIVATE_CANARY_SIM") != "" && os.Getenv("ARCLET_RUN_SCOPED_CANARY") == "1" {
		verifyScopedCanaryStudio(t, db, h, game, hash, pkg.version, ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
	} else if os.Getenv("ARCLET_PRIVATE_CANARY_SIM") != "" {
		srv := httptest.NewServer(mux)
		defer srv.Close()
		args := []any{srv.URL, map[string]string{"device": a.Device, "token": a.Token}, map[string]string{"device": b.Device, "token": b.Token}}
		payload, err := json.Marshal(args)
		must(err)
		cmd := execCommand(t, "python", "../tests/private_multiplayer_studio.py")
		cmd.Stdin = bytes.NewReader(payload)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Studio pilot: %v\n%s", err, out)
		}
		t.Logf("%s", out)
	}
	// A still-paired console cannot request another queue or Runtime ticket
	// after removal from Testers. No Production or Store calls are made.
	sqlRun(`DELETE FROM developer_testers WHERE project=$1 AND account_id=2`, game)
	call(preflight, a, "", "", 401)
	a.Action = "queueJoin"
	a.ServiceBuild = ""
	call(lobby, a, "", "", 401)
	a.Action, a.Text, a.Detail = "instanceJoin", "pilot", "hangar"
	call(lobby, a, "", "", 401)
}
