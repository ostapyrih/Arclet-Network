package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type matchIssuerFixture func(context.Context, string, devIssueRequest) (devPrincipal, error)

func (f matchIssuerFixture) Authorize(ctx context.Context, bearer string, in devIssueRequest) (devPrincipal, error) {
	return f(ctx, bearer, in)
}

func TestPrivateMatchGateway(t *testing.T) {
	slot, version := 1, 256
	scope := devBuildScope{Game: "multiplayer-canary", Version: &version, Hash: strings.Repeat("a", 128), LaunchID: 21, Slot: &slot}
	device, token, alias, lease := secret(32), secret(32), secret(32), devCredentialPrefix+secret(32)
	now := time.Now().UTC().Truncate(time.Second)
	issuerPub, issuerKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	deviceServer, issuer, dev := httptest.NewUnstartedServer(nil), httptest.NewUnstartedServer(nil), httptest.NewUnstartedServer(nil)
	origin := func(s *httptest.Server) devOrigin { return parseDevOrigin("https://" + s.Listener.Addr().String()) }
	var issued, exchanged, dispatched atomic.Int32
	var revoke, foreignHost atomic.Bool
	issuer.Config.Handler = devIssuer(devIssueConfig{
		Issuer: origin(issuer).url, Audience: origin(dev).url, KeyID: "Gateway_Test", Signer: issuerKey,
		Authority: matchIssuerFixture(func(_ context.Context, bearer string, in devIssueRequest) (devPrincipal, error) {
			if bearer != token || in.Device != device || in.LaunchID != scope.LaunchID || in.Hash != scope.Hash || in.Game != scope.Game ||
				*in.Version != version || *in.Slot != slot || in.ProofAlg != devProofP256 {
				return devPrincipal{}, errDenied
			}
			issued.Add(1)
			return devPrincipal{Device: alias, Profile: secret(32), BridgeRef: "fixture"}, nil
		}),
	})
	var cfg = devCredentialConfig{Issuer: origin(issuer).url, Audience: origin(dev).url, Keys: map[string]devTrustedKey{
		"Gateway_Test": {Public: issuerPub, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)},
	}}
	dev.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer "+token {
			t.Error("original console token escaped")
		}
		switch r.URL.Path {
		case "/api/v1/services/exchange":
			var in map[string]string
			if !devRead(w, r, &in, 4096) {
				w.WriteHeader(400)
				return
			}
			g, err := cfg.claims(in["delegation"], time.Now(), true)
			if err != nil || !verifyDevHolder(g.ProofAlg, g.ProofKey, devProofDomain+in["delegation"], in["proof"]) {
				w.WriteHeader(401)
				return
			}
			exchanged.Add(1)
			devSend(w, map[string]any{"credential": lease, "device": alias, "environment": "development", "expiresAt": now.Add(time.Minute).Unix()})
		case developmentMultiplayerPath:
			var in request
			if r.Header.Get("Authorization") != "Bearer "+lease || !devRead(w, r, &in, 2048) ||
				!scope.matches(in) || in.Device != alias || in.Token != "" || revoke.Load() {
				w.WriteHeader(401)
				return
			}
			dispatched.Add(1)
			host := "127.0.0.2"
			if foreignHost.Load() {
				host = "127.0.0.1"
			}
			devSend(w, result{Queue: &queueReply{State: "assigned"}, Ticket: strings.Repeat("b", 64), MatchHost: host,
				Token: hex.EncodeToString(make([]byte, 32))}) // sensitive/irrelevant field must not be relayed
		default:
			w.WriteHeader(404)
		}
	})
	dev.StartTLS()
	issuer.StartTLS()
	defer dev.Close()
	defer issuer.Close()
	g := &privateMatchGateway{origin: origin(deviceServer), issuer: origin(issuer), audience: origin(dev), udpHost: "127.0.0.2", udpPort: 18788, client: dev.Client()}
	deviceServer.Config.Handler, err = g.handler()
	if err != nil {
		t.Fatal(err)
	}
	deviceServer.StartTLS()
	defer deviceServer.Close()
	input := devicePrivateMultiplayerRequest{devBuildScope: scope, Device: device, Token: token, Action: "queueJoin"}
	call := func(in devicePrivateMultiplayerRequest, want int) result {
		t.Helper()
		p, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		r, err := deviceServer.Client().Post(deviceServer.URL+devicePrivateMultiplayerPath, "application/json", bytes.NewReader(p))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		if r.StatusCode != want {
			t.Fatalf("gateway: got %d want %d", r.StatusCode, want)
		}
		var out result
		if err = json.NewDecoder(r.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := call(input, 200)
	if out.MatchHost != g.udpHost || out.MatchPort != 18788 || out.Ticket == "" || out.Token != "" {
		t.Fatalf("unexpected narrow control response")
	}
	call(input, 200) // cached Dev lease; still verifies rights when used
	if issued.Load() != 1 || exchanged.Load() != 1 || dispatched.Load() != 2 {
		t.Fatal("incorrect lease cache behavior")
	}
	bad := input
	bad.LaunchID++
	call(bad, 401)
	bad = input
	bad.Action = "sessionCreate"
	call(bad, 401)
	foreignHost.Store(true)
	call(input, 401)
	foreignHost.Store(false)
	revoke.Store(true)
	call(input, 401)
}

func TestPrivateGatewayRequiresPinnedProxy(t *testing.T) {
	g := privateMatchGateway{origin: parseDevOrigin("https://arclet.test"), proxy: netip.MustParseAddr("172.18.0.1"), proxyKey: strings.Repeat("a", 64)}
	r := httptest.NewRequest(http.MethodPost, "http://arclet.test"+devicePrivateMultiplayerPath, strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.RemoteAddr = "172.18.0.1:1234"
	if g.accepts(r) {
		t.Fatal("forwarded protocol alone was trusted")
	}
	r.Header.Set(privateGatewayInlet, g.proxyKey)
	if !g.accepts(r) {
		t.Fatal("pinned proxy was rejected")
	}
	r.RemoteAddr = "172.18.0.2:1234"
	if g.accepts(r) {
		t.Fatal("marker was accepted from a wrong peer")
	}
	r.RemoteAddr = "172.18.0.1:1234"
	r.Header.Add(privateGatewayInlet, g.proxyKey)
	if g.accepts(r) {
		t.Fatal("duplicate marker was accepted")
	}
}
