package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Fixture-only bridge: production and Development are different databases
// and TLS origins. This hard-coded synthetic mapping is NOT a production
// source, an account mapping or a service provisioning procedure.
type syntheticRights struct {
	control, dev      *sql.DB
	bearer, rawDevice string
	principal         devPrincipal
	scope             devBuildScope
	unavailable       atomic.Bool
}

func (a *syntheticRights) linked(ctx context.Context, bearer, rawDevice string, slot int) (bool, error) {
	var ok bool
	err := a.control.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM sessions s JOIN profile_links p
 ON p.device=s.device AND p.slot=s.slot AND p.account_id=s.account_id
 WHERE s.digest=$1 AND s.device=$2 AND s.slot=$3 AND s.expires>now())`, digest(bearer), digest(rawDevice), slot).Scan(&ok)
	return ok, err
}

func (a *syntheticRights) Authorize(ctx context.Context, bearer string, in devIssueRequest) (devPrincipal, error) {
	ok, err := a.linked(ctx, bearer, in.Device, *in.Slot)
	if err != nil {
		return devPrincipal{}, err
	}
	if !ok || in.Game != a.scope.Game || *in.Version != *a.scope.Version || in.Hash != a.scope.Hash || *in.Slot != *a.scope.Slot {
		return devPrincipal{}, errDenied
	}
	g := devClaims{devBuildScope: in.devBuildScope, Device: a.principal.Device, Profile: a.principal.Profile}
	uid, err := a.Current(ctx, g)
	if err != nil || uid < 1 {
		return devPrincipal{}, errDenied
	}
	tx, err := a.dev.BeginTx(ctx, nil)
	if err != nil {
		return devPrincipal{}, err
	}
	defer tx.Rollback()
	if err := developmentScope(ctx, tx, uid, request{Game: g.Game, Version: g.Version, ServiceBuild: g.Hash, Device: g.Device, Slot: *g.Slot}); err != nil {
		return devPrincipal{}, err
	}
	return a.principal, nil
}

func (a *syntheticRights) Current(ctx context.Context, g devClaims) (int64, error) {
	if a.unavailable.Load() {
		return 0, errors.New("source temporarily unavailable")
	}
	if !g.devBuildScope.valid() || g.Device != a.principal.Device || g.Profile != a.principal.Profile ||
		g.Game != a.scope.Game || *g.Version != *a.scope.Version || g.Hash != a.scope.Hash || *g.Slot != *a.scope.Slot {
		return 0, errDenied
	}
	ok, err := a.linked(ctx, a.bearer, a.rawDevice, *g.Slot)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, errDenied
	}
	return 2, nil
}

func verifyPairedDevCredentials(t *testing.T, control, dev *sql.DB, game, hash string, v int) (check func(int), issue func(int)) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(db *sql.DB, q string, args ...any) { _, err := db.Exec(q, args...); must(err) }
	schema, err := os.ReadFile("../schema/development_service_credentials.sql")
	must(err)
	exec(dev, string(schema))
	firstPartyBearer, rawDevice := secret(32), secret(32)
	exec(control, "INSERT INTO consoles(device,owner_id) VALUES($1,2)", digest(rawDevice))
	exec(control, "INSERT INTO profile_links(device,slot,account_id) VALUES($1,0,2)", digest(rawDevice))
	exec(control, "INSERT INTO sessions(digest,account_id,device,slot,expires) VALUES($1,2,$2,0,now()+interval '1 hour')", digest(firstPartyBearer), digest(rawDevice))

	slot := 0
	scope := devBuildScope{Game: game, Hash: hash, Version: &v, Slot: &slot}
	a := &syntheticRights{control: control, dev: dev, bearer: firstPartyBearer, rawDevice: rawDevice, principal: devPrincipal{Profile: secret(32), Device: secret(32)}, scope: scope}
	// StartTLS sets URL after handlers need their pinned origins.
	originIssuer, originDev := httptest.NewUnstartedServer(nil), httptest.NewUnstartedServer(nil)
	issuer, audience := "https://"+originIssuer.Listener.Addr().String(), "https://"+originDev.Listener.Addr().String()
	pub, signer, err := ed25519.GenerateKey(nil)
	must(err)
	proofPub, proofSigner, err := ed25519.GenerateKey(nil)
	must(err)
	var clockMu sync.Mutex
	baseClock := time.Now().UTC().Truncate(time.Second)
	now := baseClock
	setTime := func(t time.Time) { clockMu.Lock(); defer clockMu.Unlock(); now = t }
	clock := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return now }
	keyID := "Fixture_01"
	originIssuer.Config.Handler = devIssuer(devIssueConfig{Issuer: issuer, Audience: audience, KeyID: keyID, Signer: signer, Authority: a, Clock: clock})
	devConfig := devCredentialConfig{DB: dev, Issuer: issuer, Audience: audience, Keys: map[string]devTrustedKey{keyID: {Public: pub, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}}, Authority: a, Clock: clock}
	// Mount on the separate test listener only after all Dev prerequisites.
	mux := http.NewServeMux()
	t.Setenv("ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES", "0")
	if mountDevelopmentCredentials(mux, devConfig) {
		t.Fatal("Development routes mounted while flag is disabled")
	}
	t.Setenv("ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES", "1")
	withoutAuthority := devConfig
	withoutAuthority.Authority = nil
	if mountDevelopmentCredentials(mux, withoutAuthority) {
		t.Fatal("Development routes mounted with no authority")
	}
	permitKey := os.Getenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY")
	t.Setenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY", "")
	if mountDevelopmentCredentials(mux, devConfig) {
		t.Fatal("Development routes mounted without pinning a permit key")
	}
	t.Setenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY", hex.EncodeToString(pub))
	if mountDevelopmentCredentials(mux, devConfig) {
		t.Fatal("Development routes mounted with an incorrectly reused authority key")
	}
	t.Setenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY", permitKey)
	withoutTrustedKey := devConfig
	withoutTrustedKey.Keys = nil
	if mountDevelopmentCredentials(mux, withoutTrustedKey) {
		t.Fatal("Development routes mounted without a trusted delegation key")
	}
	t.Setenv("ARCLET_ENV", "production")
	if mountDevelopmentCredentials(mux, devConfig) {
		t.Fatal("Development routes mounted in Production mode")
	}
	t.Setenv("ARCLET_ENV", "development")
	if !mountDevelopmentCredentials(mux, devConfig) {
		t.Fatal("complete local Development fixture was not mounted")
	}
	originDev.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer "+firstPartyBearer {
			t.Error("original credential reached Dev unexpectedly")
		}
		mux.ServeHTTP(w, r)
	})
	originIssuer.StartTLS()
	t.Cleanup(originIssuer.Close)
	originDev.StartTLS()
	t.Cleanup(originDev.Close)

	post := func(s *httptest.Server, path, bearer string, body any, want int) map[string]any {
		t.Helper()
		p, err := json.Marshal(body)
		must(err)
		req, err := http.NewRequest(http.MethodPost, s.URL+path, bytes.NewReader(p))
		must(err)
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		res, err := s.Client().Do(req)
		must(err)
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s returned %d; expected %d", path, res.StatusCode, want)
		}
		if res.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("missing no-store for credential flow")
		}
		var out map[string]any
		must(json.NewDecoder(res.Body).Decode(&out))
		return out
	}
	const delegate = "/api/v1/services/delegate"
	const exchange = "/api/v1/services/exchange"
	const preflight = "/api/v1/services/scoped-preflight"
	const lobby = "/api/v1/services/scoped-lobby"
	in := devIssueRequest{devBuildScope: scope, Device: rawDevice, ProofKey: hex.EncodeToString(proofPub)}
	post(originIssuer, delegate, "", in, 401)
	wrongSlot := in
	wrong := 1
	wrongSlot.Slot = &wrong
	post(originIssuer, delegate, firstPartyBearer, wrongSlot, 401)
	delegation := func(want int) string {
		out := post(originIssuer, delegate, firstPartyBearer, in, want)
		if want != 200 {
			return ""
		}
		raw, _ := out["delegation"].(string)
		if raw == "" {
			t.Fatal("missing delegation")
		}
		return raw
	}
	proof := func(raw string) map[string]string {
		return map[string]string{"delegation": raw, "proof": hex.EncodeToString(ed25519.Sign(proofSigner, []byte(devProofDomain+raw)))}
	}
	raw := delegation(200)
	claims, err := devConfig.claims(raw, clock(), true)
	must(err)
	if claims.Profile != a.principal.Profile || claims.Device != a.principal.Device || claims.Audience != audience || strings.Contains(raw, firstPartyBearer) {
		t.Fatal("signed delegation did not carry exact isolated pseudonyms/audience")
	}
	different := devConfig
	different.Audience = "https://unrelated.invalid"
	if _, err := different.claims(raw, clock(), true); err != errDenied {
		t.Fatal("delegate accepted on unrelated origin")
	}
	different = devConfig
	different.Keys = map[string]devTrustedKey{}
	if _, err := different.claims(raw, clock(), true); err != errDenied {
		t.Fatal("delegate accepted after key retired")
	}

	out := post(originDev, exchange, "", proof(raw), 200)
	credential, _ := out["credential"].(string)
	if !strings.HasPrefix(credential, devCredentialPrefix) || out["environment"] != "development" ||
		out["device"] != a.principal.Device || out["profile"] != a.principal.Profile {
		t.Fatal("missing scoped credential and dev identity")
	}
	post(originDev, exchange, "", proof(raw), 401)
	a2 := request{Game: game, Version: &v, ServiceBuild: hash, Device: a.principal.Device, Slot: slot}
	post(originDev, preflight, credential, a2, 200)
	a2.Action = "dataWrite"
	a2.Text = "paired"
	a2.Detail = "fixture"
	a2.Operation = "beef"
	write := post(originDev, lobby, credential, a2, 200)
	rev, ok := write["next"].(float64)
	if !ok || rev < 1 {
		t.Fatal("missing record revision")
	}
	a2.Action = "dataRead"
	a2.Operation = ""
	if got := post(originDev, lobby, credential, a2, 200); got["value"] != "beef" {
		t.Fatal("scoped record not readable")
	}
	a2.Action = "cloudHead"
	post(originDev, lobby, credential, a2, 401)
	a2.Action = "dataDelete"
	a2.Job = int64(rev)
	post(originDev, lobby, credential, a2, 200)
	a2.Action = ""
	inWithDifferentDigest := a2
	inWithDifferentDigest.ServiceBuild = strings.Repeat("3", 128)
	post(originDev, preflight, credential, inWithDifferentDigest, 401)

	pending := delegation(200)
	setTime(baseClock.Add(devDelegationTTL))
	post(originDev, exchange, "", proof(pending), 401)
	post(originDev, preflight, credential, a2, 200)
	setTime(baseClock.Add(devCredentialTTL))
	post(originDev, preflight, credential, a2, 401)
	setTime(baseClock)
	a.unavailable.Store(true)
	post(originDev, preflight, credential, a2, 503)
	a.unavailable.Store(false)
	exec(control, "UPDATE sessions SET expires=now()-interval '1 second' WHERE digest=$1", digest(firstPartyBearer))
	post(originDev, preflight, credential, a2, 401)
	_ = delegation(401)
	exec(control, "UPDATE sessions SET expires=now()+interval '1 hour' WHERE digest=$1", digest(firstPartyBearer))
	t.Log("paired HTTPS origins: first-party linked profile authorized; signed grant consumed once; separate scoped credential did service actions and revoked/expired closed")
	return func(want int) { post(originDev, preflight, credential, a2, want) }, func(want int) { _ = delegation(want) }
}
