package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func verifySQLDevAuthority(t *testing.T, db, control *sql.DB, game, hash string, v int) func(int) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	input := func(body any) *bytes.Reader { raw, err := json.Marshal(body); must(err); return bytes.NewReader(raw) }
	fixtureHub := &hub{db: db}
	pair := http.NewServeMux()
	pair.Handle("POST /api/v1/id/{op}", identity(db, fixtureHub))
	postID := func(op string, payload request, cookie string, want int) result {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/id/"+op, input(payload))
		req.Header.Set("Content-Type", "application/json")
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
		}
		rec := httptest.NewRecorder()
		pair.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s pairing status: %d != %d", op, rec.Code, want)
		}
		var out result
		must(json.NewDecoder(rec.Body).Decode(&out))
		return out
	}
	slot := 1
	device, webToken := secret(32), secret(32)
	_, err := db.Exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,2,now()+interval '1 hour')", digest(webToken))
	must(err)
	link := func(dev string) string {
		start := postID("start", request{Device: dev, Slot: slot}, "", 200)
		if start.Ticket == "" || start.Code == "" {
			t.Fatal("pairing did not create an approval")
		}
		postID("approve", request{Code: start.Code}, webToken, 200)
		finish := postID("finish", request{Device: dev, Slot: slot, Ticket: start.Ticket, Nick: "GardenTester"}, "", 200)
		if !keyRE.MatchString(finish.Token) {
			t.Fatal("no linked device session")
		}
		return finish.Token
	}
	token := link(device)
	t.Setenv("ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES", "1")
	srv := httptest.NewUnstartedServer(nil)
	origin := "https://" + srv.Listener.Addr().String()
	_, signer, err := ed25519.GenerateKey(rand.Reader)
	must(err)
	testClock := time.Now()
	if _, err := developmentTLSHandler(context.Background(), control, origin, signer, "Fixture_Live", testClock.Add(-time.Hour), testClock.Add(time.Hour), nil); err == nil {
		t.Fatal("configured with the control database")
	}
	handler, err := developmentTLSHandler(context.Background(), db, origin, signer, "Fixture_Live", testClock.Add(-time.Hour), testClock.Add(time.Hour), nil)
	must(err)
	cloudHandler, cloudCfg := cloudDevFixture(t, handler, db, control, origin, signer, testClock, game, hash, v)
	srv.Config.Handler = cloudHandler
	srv.StartTLS()
	t.Cleanup(srv.Close)
	post := func(op, bearer string, body any, want int) map[string]any {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/services/"+op, input(body))
		must(err)
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		res, err := srv.Client().Do(req)
		must(err)
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s scoped HTTP status: %d != %d", op, res.StatusCode, want)
		}
		var out map[string]any
		must(json.NewDecoder(res.Body).Decode(&out))
		return out
	}
	epPub, epSigner, err := ed25519.GenerateKey(rand.Reader)
	must(err)
	q := devIssueRequest{devBuildScope: devBuildScope{Game: game, Hash: hash, Version: &v, Slot: &slot}, Device: device, ProofKey: hex.EncodeToString(epPub)}
	wrong := q
	wrong.Hash = strings.Repeat("3", 128)
	post("delegate", token, wrong, 401)
	post("delegate", secret(32), q, 401)
	mint := func() (string, request) {
		t.Helper()
		raw, ok := post("delegate", token, q, 200)["delegation"].(string)
		if !ok || raw == "" {
			t.Fatal("no one-time delegation")
		}
		body := map[string]string{"delegation": raw, "proof": hex.EncodeToString(ed25519.Sign(epSigner, []byte(devProofDomain+raw)))}
		out := post("exchange", "", body, 200)
		post("exchange", "", body, 401)
		key, ok := out["credential"].(string)
		alias, present := out["device"].(string)
		if !ok || !present || alias == device || !strings.HasPrefix(key, devCredentialPrefix) {
			t.Fatal("invalid Dev aliases or credential")
		}
		return key, request{Game: game, Version: &v, Slot: slot, ServiceBuild: hash, Device: alias}
	}
	lease, scope := mint()
	checkCloud := checkDevelopmentCloudData(t, srv, cloudCfg, token, lease)
	post("scoped-preflight", lease, scope, 200)
	post("scoped-preflight", token, scope, 401)
	outbound := scope
	outbound.Action = "dataRead"
	outbound.Text = "inventory"
	outbound.Detail = "slot1"
	if got := post("scoped-lobby", lease, outbound, 200); got["value"] != "010203" {
		t.Fatal("scoped read did not see Development inventory")
	}
	postID("logout", request{Device: device, Slot: slot, Token: token}, "", 200)
	checkCloud(lease, 403)
	post("scoped-preflight", lease, scope, 401)
	post("delegate", token, q, 401)
	device = secret(32)
	token = link(device)
	q.Device = device
	lease, scope = mint()
	checkCloud(lease, 200)
	post("scoped-preflight", lease, scope, 200)
	t.Log("real SQL authority: paired Development profile through the actual API, denied other digests/control DB, minted scoped credential, read Dev-only content and denied it immediately after logout")
	return func(want int) {
		post("scoped-preflight", lease, scope, want)
		if want == 401 {
			checkCloud(lease, 403)
		} else {
			checkCloud(lease, want)
		}
	}
}
