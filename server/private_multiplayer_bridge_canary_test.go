package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// Whole Canary with real WASM, two signed scoped clients, HTTPS and UDP.
// The remote authorization authority is a test TLS endpoint: no production
// account, device credential, Store entry or external dependency is used.
func verifyScopedCanaryStudio(t *testing.T, db *sql.DB, h *hub, game, hash string, version int, pub ed25519.PublicKey) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := db.Exec(q, args...)
		must(err)
	}
	credentials, err := os.ReadFile("../schema/development_service_credentials.sql")
	must(err)
	exec(string(credentials))
	schema, err := os.ReadFile("../schema/development_bridge_subjects.sql")
	must(err)
	exec(string(schema))
	exec(`INSERT INTO development_bridge_projects(game,enabled) VALUES($1,true)`, game)
	var current atomic.Bool
	current.Store(true)
	rights := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == bridgeCurrentPath && r.Method == http.MethodPost && current.Load() {
			w.WriteHeader(204)
		} else {
			w.WriteHeader(401)
		}
	}))
	defer rights.Close()
	srv := httptest.NewUnstartedServer(nil)
	base := "https://" + srv.Listener.Addr().String()
	issuer, signing, err := ed25519.GenerateKey(rand.Reader)
	must(err)
	bridge := devBridgeAuthority{db: db, issuer: rights.URL, client: rights.Client(), autoMetadata: pub, allowPrivateWASM: true}
	now := time.Now().UTC().Truncate(time.Second)
	c := devCredentialConfig{DB: db, Issuer: "https://issuer.test", Audience: base, Authority: bridge, scope: bridgeRegistrationScope(pub),
		Keys: map[string]devTrustedKey{"Scoped_Canary": {Public: issuer, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}}}
	t.Setenv("ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES", "1")
	t.Setenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY", hex.EncodeToString(pub))
	fixture := func(uid, launch int64) map[string]any {
		profile, device, token := secret(32), secret(32), secret(32)
		slot := 0
		g := devClaims{devBuildScope: devBuildScope{Game: game, Hash: hash, Version: &version, LaunchID: launch, Slot: &slot},
			Issuer: c.Issuer, Audience: c.Audience, KeyID: "Scoped_Canary", Nonce: secret(32), Issued: now.Unix(), Expires: now.Add(time.Minute).Unix(),
			Profile: profile, Device: device, ProofAlg: devProofP256, BridgeRef: "fixture",
			ProofKey: "04" + elliptic.P256().Params().Gx.Text(16) + elliptic.P256().Params().Gy.Text(16)}
		payload, err := json.Marshal(g)
		must(err)
		raw := base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(signing, append([]byte(devProofDomain), payload...)))
		exec(`INSERT INTO development_bridge_subjects(profile_alias,actor_id) VALUES($1,$2)`, profile, uid)
		exec(`INSERT INTO development_service_credentials(credential_digest,delegation_digest,claims,valid_until,replay_until)
 VALUES($1,$2,jsonb_build_object('delegation',$3::text,'account',$4::bigint),$5,$5)`, digest(token), digest(g.Nonce), raw, uid, now.Add(time.Minute))
		return map[string]any{"device": device, "token": devCredentialPrefix + token, "slot": slot, "buildSHA512": hash}
	}
	a, b := fixture(2, 1), fixture(3, 2)
	srv.Config.Handler, err = developmentMultiplayerAdmissionHandler(c, h.privateMultiplayerDispatch("127.0.0.1"))
	must(err)
	srv.StartTLS()
	defer srv.Close()
	cert := filepath.Join(t.TempDir(), "ca.pem")
	must(os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600))
	payload, err := json.Marshal([]any{srv.URL, a, b, cert})
	must(err)
	cmd := execCommand(t, "python", "../tests/private_multiplayer_studio.py")
	cmd.Stdin = bytes.NewReader(payload)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Scoped Studio pilot: %v\n%s", err, output)
	}
	t.Logf("%s", output)
	check := func(want int) {
		t.Helper()
		q, err := json.Marshal(request{Action: "renew", Game: game, Version: &version, ServiceBuild: hash, Slot: 0, Device: a["device"].(string)})
		must(err)
		req, err := http.NewRequest(http.MethodPost, srv.URL+developmentMultiplayerPath, bytes.NewReader(q))
		must(err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+a["token"].(string))
		resp, err := srv.Client().Do(req)
		must(err)
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("heartbeat: got %d want %d", resp.StatusCode, want)
		}
	}
	check(200)
	current.Store(false)
	check(401)
}
