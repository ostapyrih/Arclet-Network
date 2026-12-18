package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha512"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func verifyBridgeRegisteredMultiplayer(t *testing.T, dev *sql.DB) {
	t.Helper()
	filename := os.Getenv("ARCLET_PRIVATE_CANARY_PACKAGE")
	if filename == "" {
		t.Skip("set ARCLET_PRIVATE_CANARY_PACKAGE to the CI multiplayer-canary.arc")
	}
	const game = "multiplayer-canary"
	t.Setenv("ARCLET_ENV", "development")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := dev.Exec(q, args...)
		must(err)
	}
	blob, err := os.ReadFile(filename)
	must(err)
	info, err := inspectDeveloperPackage(game, blob)
	must(err)
	if info.policy&4 == 0 {
		t.Fatal("canary missing server module")
	}
	hash := fmt.Sprintf("%x", sha512.Sum512(blob))
	seed := randBytesForServiceFixture()
	pub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	permit, start, end, err := issueTestPermit(seed, game, hash, time.Now().Add(-time.Minute))
	must(err)
	exec(`INSERT INTO developer_projects(game,owner_id,title) VALUES($1,1,'Private Multiplayer Canary')`, game)
	exec(`INSERT INTO development_bridge_projects(game,enabled) VALUES($1,true)`, game)
	slot := 0
	scope := devBuildScope{Game: game, Version: &info.version, Hash: hash, Slot: &slot, LaunchID: 1}
	grant := devClaims{devBuildScope: scope, Profile: secret(32)}
	meta := metadataProjection{Game: game, Version: info.version, Hash: hash, Permit: permit, Start: *start, End: *end, Bytes: len(blob), Architectures: info.arches, Policy: info.policy}
	bridge := devBridgeAuthority{db: dev, autoMetadata: pub}
	apply := func(meta metadataProjection, allowed bool) int64 {
		t.Helper()
		wire, err := json.Marshal(meta)
		must(err)
		uid, err := bridge.applyProjection(t.Context(), grant, bytes.NewReader(wire))
		if allowed {
			if err != nil {
				t.Fatalf("valid exact registration rejected: %v; policy=%x arches=%q", err, meta.Policy, meta.Architectures)
			}
			if uid <= 2 {
				t.Fatal("expected distinct scoped subject")
			}
		} else if !errors.Is(err, errDenied) || uid != 0 {
			t.Fatalf("unexpected authorization result: %d / %v", uid, err)
		}
		return uid
	}
	apply(meta, false) // disabled by default
	bridge.allowPrivateWASM = true
	apply(meta, false) // metadata cannot install executable code
	var count int
	must(dev.QueryRow("SELECT count(*) FROM development_modules WHERE game=$1", game).Scan(&count))
	if count != 0 {
		t.Fatal("metadata unexpectedly registered a module")
	}
	exec(`INSERT INTO developer_builds(project,version,bytes,architectures,sha512,policy,test_permit,test_signed_at,test_expires_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, game, info.version, len(blob), info.arches, hash, info.policy, permit, start, end)
	tx, err := dev.Begin()
	must(err)
	defer tx.Rollback()
	if e := activateTest(t.Context(), tx, 1, request{Game: game, Code: hash}, func(_ context.Context, id, code string) ([]byte, error) {
		if id != game || code != hash {
			t.Fatal("registration requested wrong artifact")
		}
		return blob, nil
	}); e != nil {
		t.Fatalf("activate exact module: %v", e)
	}
	must(tx.Commit())
	mismatch := meta
	mismatch.Bytes++
	apply(mismatch, false)
	mismatch = meta
	mismatch.Hash = hex.EncodeToString(make([]byte, 64))
	apply(mismatch, false)
	exec("UPDATE developer_builds SET original_release=true WHERE project=$1", game)
	apply(meta, false)
	exec("UPDATE developer_builds SET original_release=false WHERE project=$1", game)
	uid := apply(meta, true)
	if apply(meta, true) != uid {
		t.Fatal("same subject received a different local actor")
	}
	bridge.allowPrivateWASM = false
	apply(meta, false)
	bridge.allowPrivateWASM = true
	exec("UPDATE development_bridge_projects SET enabled=false WHERE game=$1", game)
	apply(meta, false)
	exec("UPDATE development_bridge_projects SET enabled=true WHERE game=$1", game)
	verifyPrivateMultiplayerControl(t, dev, bridge, grant, uid)
	exec("DELETE FROM match_modules WHERE game=$1", game)
	apply(meta, false)
}

// Exercise the dedicated HTTPS handler with a stored delegation. The rights
// authority is a fixture endpoint; the dispatch hook records what would reach
// the private hub. This test makes no claim about firmware or UDP admission.
func verifyPrivateMultiplayerControl(t *testing.T, db *sql.DB, bridge devBridgeAuthority, g devClaims, uid int64) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	issuer, signer, err := ed25519.GenerateKey(rand.Reader)
	must(err)
	var rights atomic.Bool
	rights.Store(true)
	current := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rights.Load() && r.URL.Path == bridgeCurrentPath && r.Method == http.MethodPost {
			w.WriteHeader(204)
		} else {
			w.WriteHeader(401)
		}
	}))
	defer current.Close()
	bridge.issuer, bridge.client = current.URL, current.Client()
	endpoint := httptest.NewUnstartedServer(nil)
	g.Issuer, g.Audience, g.KeyID = "https://issuer.test", "https://"+endpoint.Listener.Addr().String(), "Multiplayer_Test"
	g.Device, g.Nonce, g.BridgeRef = secret(32), secret(32), "fixture"
	g.Issued, g.Expires = now.Unix(), now.Add(time.Minute).Unix()
	g.ProofAlg = devProofP256
	g.ProofKey = "04" + elliptic.P256().Params().Gx.Text(16) + elliptic.P256().Params().Gy.Text(16)
	data, err := json.Marshal(g)
	must(err)
	raw := base64.RawURLEncoding.EncodeToString(data) + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(signer, append([]byte(devProofDomain), data...)))
	token := secret(32)
	_, err = db.Exec(`INSERT INTO development_service_credentials(credential_digest,delegation_digest,claims,valid_until,replay_until)
 VALUES($1,$2,jsonb_build_object('delegation',$3::text,'account',$4::bigint),$5,$5)`,
		digest(token), digest(g.Nonce), raw, uid, now.Add(time.Minute))
	must(err)
	var dispatched atomic.Int32
	config := devCredentialConfig{DB: db, Issuer: g.Issuer, Audience: g.Audience, Authority: bridge, scope: bridgeRegistrationScope(bridge.autoMetadata),
		Keys: map[string]devTrustedKey{g.KeyID: {Public: issuer, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}}}
	t.Setenv("ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES", "1")
	t.Setenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY", hex.EncodeToString(bridge.autoMetadata))
	endpoint.Config.Handler, err = developmentMultiplayerAdmissionHandler(config, func(_ context.Context, a privateMultiplayerAdmission, in request) (result, error) {
		dispatched.Add(1)
		if a.actor != uid || a.scope.Hash != g.Hash || a.scope.LaunchID != g.LaunchID ||
			a.until.After(now.Add(time.Minute)) || in.Device != "" || in.Token != "" || in.Operation != "" {
			return result{}, fmt.Errorf("unsafe scope transmitted")
		}
		return result{Queue: &queueReply{State: "waiting"}}, nil
	})
	must(err)
	endpoint.StartTLS()
	defer endpoint.Close()
	valid := request{Game: g.Game, Version: g.Version, Slot: *g.Slot, Device: g.Device, ServiceBuild: g.Hash, Action: "queueJoin"}
	call := func(in request, bearer string, code int) {
		t.Helper()
		b, err := json.Marshal(in)
		must(err)
		req, err := http.NewRequest(http.MethodPost, endpoint.URL+developmentMultiplayerPath, bytes.NewReader(b))
		must(err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+bearer)
		resp, err := endpoint.Client().Do(req)
		must(err)
		defer resp.Body.Close()
		if resp.StatusCode != code {
			t.Fatalf("%s: got %d want %d", in.Action, resp.StatusCode, code)
		}
	}
	call(valid, token, 401) // normal bearer
	call(valid, devCredentialPrefix+token, 200)
	invalid := valid
	invalid.Device = secret(32)
	call(invalid, devCredentialPrefix+token, 401)
	invalid = valid
	invalid.Action = "gameRPC"
	call(invalid, devCredentialPrefix+token, 401)
	rights.Store(false)
	call(valid, devCredentialPrefix+token, 401)
	if dispatched.Load() != 1 {
		t.Fatalf("dispatched %d times", dispatched.Load())
	}
}

func TestPrivateMultiplayerControlActions(t *testing.T) {
	queueCode := strings.Repeat("7", 64)
	room := "abcd1234abcd"
	for _, test := range []struct {
		in   request
		want bool
	}{
		{request{Action: "queueJoin"}, true},
		{request{Action: "queuePoll", Code: queueCode}, true},
		{request{Action: "queueCancel", Code: queueCode}, true},
		{request{Action: "instanceJoin", Text: "pilot", Detail: "-128,-128"}, true},
		{request{Action: "instancePrepare", Text: "pilot", Detail: "任意"}, true},
		{request{Action: "instanceTransfer", Text: "pilot", Detail: "outpost", Code: room}, true},
		{request{Action: "sessionLeave", Code: room}, true},
		{request{Action: "queueJoin", Code: room}, false},
		{request{Action: "queuePoll", Code: room}, false},
		{request{Action: "instanceTransfer", Text: "pilot", Detail: "outpost"}, false},
		{request{Action: "instanceJoin", Text: "pilot", Detail: "bad\nkey"}, false},
		{request{Action: "sessionCreate"}, false},
		{request{Action: "sessionFind"}, false},
		{request{Action: "gameRPC"}, false},
		{request{Action: "cloudGet"}, false},
	} {
		if got := validPrivateMultiplayerAction(test.in); got != test.want {
			t.Errorf("%s: got %t want %t", test.in.Action, got, test.want)
		}
	}
}
