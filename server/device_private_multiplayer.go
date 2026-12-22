package main

// Production is only the device-facing gateway. The dedicated Development
// deployment issues and consumes match tickets. Nothing falls back to Store.
import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"sync"
	"time"
)

const devicePrivateMultiplayerPath = "/api/v1/id/testers-multiplayer"
const privateGatewayInlet = "X-Arclet-Multiplayer-Inlet"

type devicePrivateMultiplayerRequest struct {
	devBuildScope
	Device string
	Token  string
	Action string
	Code   string
	Text   string
	Detail string
}

type privateGatewayLease struct {
	credential string
	alias      string
	end        time.Time
}

type privateMatchGateway struct {
	origin, issuer, audience devOrigin
	udpHost                  string
	udpPort                  int
	proxy                    netip.Addr
	proxyKey                 string
	client                   *http.Client
	mu                       sync.Mutex
	leases                   map[string]privateGatewayLease
}

func configuredDevicePrivateMultiplayer() (http.Handler, error) {
	if !flagEnabled("ARCLET_ENABLE_DEVICE_PRIVATE_MULTIPLAYER") {
		return nil, nil
	}
	if os.Getenv("ARCLET_ENV") != "production" || !flagEnabled("ARCLET_ENABLE_TESTERS_BRIDGE_ISSUER") {
		return nil, errors.New("private multiplayer gateway requires the configured Production Testers issuer")
	}
	host := os.Getenv("ARCLET_PRIVATE_MATCH_UDP_HOST")
	port, err := strconv.Atoi(os.Getenv("ARCLET_PRIVATE_MATCH_UDP_PORT"))
	if err != nil || port < 1 || port > 65535 || !privateMatchHost(host) {
		return nil, errors.New("private multiplayer UDP destination is missing or invalid")
	}
	proxy, err := netip.ParseAddr(os.Getenv("ARCLET_PRIVATE_MATCH_PROXY_IP"))
	key := os.Getenv("ARCLET_PRIVATE_MATCH_PROXY_KEY")
	if err != nil || !keyRE.MatchString(key) {
		return nil, errors.New("private multiplayer gateway proxy inlet must be configured")
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if os.Getenv("ARCLET_PRIVATE_MATCH_CA_FILE") != "" {
		roots, err := rootsAt("ARCLET_PRIVATE_MATCH_CA_FILE")
		if err != nil {
			return nil, errors.New("private multiplayer gateway TLS roots invalid")
		}
		tlsConfig.RootCAs = roots
	}
	g := &privateMatchGateway{origin: parseDevOrigin(arcletProductionOrigin),
		issuer:   parseDevOrigin(os.Getenv("ARCLET_BRIDGE_ISSUER_ORIGIN")),
		audience: parseDevOrigin(os.Getenv("ARCLET_BRIDGE_DEV_AUDIENCE")),
		udpHost:  host, udpPort: port, proxy: proxy.Unmap(), proxyKey: key, client: &http.Client{Transport: &http.Transport{
			TLSClientConfig: tlsConfig, MaxIdleConnsPerHost: 4,
		}}}
	return g.handler()
}

func (g *privateMatchGateway) accepts(r *http.Request) bool {
	if r.Host != g.origin.host || r.Method != http.MethodPost || r.URL.Path != devicePrivateMultiplayerPath ||
		r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.EscapedPath() != r.URL.Path ||
		!gameCloudNative(r) || !gameCloudPayload(r, 2048) || len(r.Header.Values("Authorization")) != 0 {
		return false
	}
	if r.TLS != nil {
		return true
	}
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !g.proxy.IsValid() || !keyRE.MatchString(g.proxyKey) {
		return false
	}
	ip, err := netip.ParseAddr(peer)
	mark := r.Header.Values(privateGatewayInlet)
	return err == nil && ip.Unmap() == g.proxy && len(mark) == 1 &&
		subtle.ConstantTimeCompare([]byte(mark[0]), []byte(g.proxyKey)) == 1
}

func (g *privateMatchGateway) handler() (http.Handler, error) {
	if g.origin.url == "" || g.issuer.url == "" || g.audience.url == "" || g.origin == g.audience ||
		g.issuer == g.audience || !privateMatchHost(g.udpHost) || g.udpPort < 1 || g.udpPort > 65535 || g.client == nil {
		return nil, errDenied
	}
	var budget limiter
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		if !g.accepts(r) {
			devDeny(w, nil)
			return
		}
		var in devicePrivateMultiplayerRequest
		if !gameCloudDecodeLimit(w, r, &in, 2048) || !in.devBuildScope.valid() || in.LaunchID < 1 ||
			!keyRE.MatchString(in.Device) || !keyRE.MatchString(in.Token) {
			devDeny(w, nil)
			return
		}
		req := request{Game: in.Game, Version: in.Version, Slot: *in.Slot, ServiceBuild: in.Hash, Action: in.Action, Code: in.Code, Text: in.Text, Detail: in.Detail}
		if !validPrivateMultiplayerAction(req) {
			devDeny(w, nil)
			return
		}
		if !budget.allow(in.Token, 120) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		lease, err := g.lease(ctx, in)
		if err != nil {
			devDeny(w, err)
			return
		}
		var out result
		req.Device = lease.alias
		// A request is never retried automatically: an admission or leave
		// could already have completed on the other side.
		if err = g.post(ctx, g.audience, developmentMultiplayerPath, lease.credential, req, &out); err != nil {
			devDeny(w, err)
			return
		}
		if out.Ticket != "" {
			if !keyRE.MatchString(out.Ticket) || out.MatchHost != g.udpHost {
				devDeny(w, errDenied)
				return
			}
			out.MatchPort = g.udpPort
		}
		// Return only the narrow control reply; never relay identity or token
		// fields from the dedicated Development server.
		devSend(w, result{Queue: out.Queue, Instance: out.Instance, Lobby: out.Lobby, Code: out.Code, Ticket: out.Ticket,
			MatchHost: out.MatchHost, MatchPort: out.MatchPort})
	}), nil
}

func (g *privateMatchGateway) lease(ctx context.Context, in devicePrivateMultiplayerRequest) (privateGatewayLease, error) {
	scope, _ := json.Marshal(in.devBuildScope)
	key := string(digest("arclet-multiplayer-gateway\x00" + in.Token + in.Device + string(scope)))
	now := time.Now()
	g.mu.Lock()
	cached, ok := g.leases[key]
	g.mu.Unlock()
	if ok && now.Add(5*time.Second).Before(cached.end) {
		return cached, nil
	}
	holder, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return privateGatewayLease{}, err
	}
	var grant struct{ Delegation string }
	issue := devIssueRequest{devBuildScope: in.devBuildScope, Device: in.Device, ProofAlg: devProofP256,
		ProofKey: hex.EncodeToString(elliptic.Marshal(holder.Curve, holder.X, holder.Y))}
	if err = g.post(ctx, g.issuer, "/api/v1/services/delegate", in.Token, issue, &grant); err != nil {
		return privateGatewayLease{}, err
	}
	if len(grant.Delegation) < 1 || len(grant.Delegation) > 2500 {
		return privateGatewayLease{}, errDenied
	}
	proof := sha256.Sum256([]byte(devProofDomain + grant.Delegation))
	r, s, err := ecdsa.Sign(rand.Reader, holder, proof[:])
	if err != nil {
		return privateGatewayLease{}, err
	}
	var sig [64]byte
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	var exchanged struct {
		Credential, Device, Environment string
		ExpiresAt                       int64
	}
	if err = g.post(ctx, g.audience, "/api/v1/services/exchange", "", map[string]string{
		"delegation": grant.Delegation, "proof": hex.EncodeToString(sig[:]),
	}, &exchanged); err != nil {
		return privateGatewayLease{}, err
	}
	expiry := time.Unix(exchanged.ExpiresAt, 0)
	if exchanged.Environment != "development" ||
		len(exchanged.Credential) != 4+64 || exchanged.Credential[:4] != devCredentialPrefix ||
		!keyRE.MatchString(exchanged.Credential[4:]) || !keyRE.MatchString(exchanged.Device) ||
		!now.Before(expiry) || expiry.After(now.Add(devCredentialTTL+time.Second)) {
		return privateGatewayLease{}, errDenied
	}
	fresh := privateGatewayLease{credential: exchanged.Credential, alias: exchanged.Device, end: expiry}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.leases == nil {
		g.leases = make(map[string]privateGatewayLease)
	}
	for k, v := range g.leases {
		if !now.Before(v.end) {
			delete(g.leases, k)
		}
	}
	if _, exists := g.leases[key]; !exists && len(g.leases) >= privateMatchLeaseLimit {
		return privateGatewayLease{}, errInstanceQuota
	}
	g.leases[key] = fresh
	return fresh, nil
}

func (g *privateMatchGateway) post(ctx context.Context, origin devOrigin, path, bearer string, in, out any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin.url+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	client := *g.client
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 200:
		dec := json.NewDecoder(io.LimitReader(res.Body, 4096))
		if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
			return errDenied
		}
		return nil
	case 401, 403:
		return errDenied
	case 409:
		return errConflict
	default:
		return errInstanceUnavailable
	}
}
