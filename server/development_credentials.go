package main

// Additional credential transport for the isolated Development route. These
// candidate handlers are deliberately not installed by main: no production
// pairing/rights provider has been connected or approved.
import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const devDelegationTTL = 60 * time.Second
const devCredentialTTL = 5 * time.Minute
const devProofDomain = "arclet-development-grant:v1:"
const devCredentialPrefix = "dv1."

type devBuildScope struct {
	Game     string `json:"game"`
	Version  *int   `json:"version"`
	Hash     string `json:"buildSHA512"`
	LaunchID int64  `json:"launchID,omitempty"`
	Slot     *int   `json:"slot"`
}

func (s devBuildScope) valid() bool {
	return projectID.MatchString(s.Game) && len(s.Game) <= 32 && s.Version != nil && *s.Version >= 0 &&
		*s.Version <= 0xffffff && buildHash.MatchString(s.Hash) && s.Slot != nil && *s.Slot >= 0 && *s.Slot < 4 && s.LaunchID >= 0
}

func (s devBuildScope) matches(r request) bool {
	return r.Game == s.Game && r.Version != nil && *r.Version == *s.Version && r.ServiceBuild == s.Hash && r.Slot == *s.Slot
}

type devIssueRequest struct {
	devBuildScope
	Device   string `json:"device"`
	ProofKey string `json:"proofKey"`
	ProofAlg string `json:"proofAlg,omitempty"`
}

type devClaims struct {
	devBuildScope
	Issuer    string `json:"iss"`
	Audience  string `json:"aud"`
	KeyID     string `json:"kid"`
	Nonce     string `json:"jti"`
	Issued    int64  `json:"iat"`
	Expires   int64  `json:"exp"`
	Profile   string `json:"profile"`
	Device    string `json:"device"`
	ProofKey  string `json:"proofKey"`
	ProofAlg  string `json:"proofAlg,omitempty"`
	BridgeRef string `json:"bridgeRef,omitempty"`
}

type devPrincipal struct {
	Profile, Device string // unrelated, deployment-scoped opaque identifiers
	BridgeRef       string
}

// Issuer must validate the current first-party device token, profile+slot link,
// exact build permit, and delegated rights. Return only pseudonyms; neither
// reusable token nor raw device identifier goes into a Development request.
type devIssuingAuthority interface {
	Authorize(context.Context, string, devIssueRequest) (devPrincipal, error)
}

// Must validate current authoritative rights AND map pseudonyms to this Dev
// database's identity, never map by shared raw account ID or by nickname. This
// is called during exchange AND every operation; the provider must deny stale
// proof or a source failure, not silently use a stale cached allow.
type devCurrentAuthority interface {
	Current(context.Context, devClaims) (int64, error)
}

type devOrigin struct{ url, host string }

func parseDevOrigin(raw string) devOrigin {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || raw != "https://"+u.Host {
		return devOrigin{}
	}
	return devOrigin{url: raw, host: u.Host}
}

func devHTTP(w http.ResponseWriter, r *http.Request, origin devOrigin) bool {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	return origin.url != "" && r.Host == origin.host && r.TLS != nil && r.Method == http.MethodPost &&
		r.Header.Get("Content-Type") == "application/json" && r.Header.Get("Sec-Fetch-Site") != "cross-site" &&
		r.Header.Get("Cookie") == "" && r.URL.RawQuery == ""
}

func devRead(w http.ResponseWriter, r *http.Request, in any, max int64) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, max))
	dec.DisallowUnknownFields()
	return dec.Decode(in) == nil && dec.Decode(&struct{}{}) == io.EOF
}

func devSend(w http.ResponseWriter, body any) {
	_ = json.NewEncoder(w).Encode(body)
}

func devDeny(w http.ResponseWriter, err error) {
	if errors.Is(err, errConflict) {
		w.WriteHeader(http.StatusConflict)
	} else if err == nil || errors.Is(err, errDenied) || errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(http.StatusUnauthorized)
	} else {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	devSend(w, map[string]string{"error": "development authorization unavailable"})
}

type devIssueConfig struct {
	Issuer, Audience, KeyID string
	Signer                  ed25519.PrivateKey
	Authority               devIssuingAuthority
	singleDevOrigin         bool
	Clock                   func() time.Time
}

// HTTPS and fixed audience are instance configuration, never taken from an app
// request. Fixture server gives each configured origin its own TLS listener.
func devIssuer(c devIssueConfig) http.Handler {
	issuer, audience := parseDevOrigin(c.Issuer), parseDevOrigin(c.Audience)
	if c.Clock == nil {
		c.Clock = time.Now
	}
	enabled := issuer.url != "" && audience.url != "" && (issuer != audience || c.singleDevOrigin) && nickRE.MatchString(c.KeyID) &&
		len(c.Signer) == ed25519.PrivateKeySize && c.Authority != nil
	var rate limiter
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !enabled || !devHTTP(w, r, issuer) || r.URL.Path != "/api/v1/services/delegate" {
			devDeny(w, nil)
			return
		}
		var in devIssueRequest
		bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || !keyRE.MatchString(bearer) || !devRead(w, r, &in, 2048) || !in.devBuildScope.valid() ||
			!keyRE.MatchString(in.Device) || !validDevHolder(in.ProofAlg, in.ProofKey) {
			devDeny(w, nil)
			return
		}
		if !rate.allow(bearer, 120) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		principal, err := c.Authority.Authorize(ctx, bearer, in)
		if err != nil {
			devDeny(w, err)
			return
		}
		if !keyRE.MatchString(principal.Profile) || !keyRE.MatchString(principal.Device) || principal.Device == in.Device {
			devDeny(w, nil)
			return
		}
		nonce, err := devRandom()
		if err != nil {
			devDeny(w, err)
			return
		}
		now := c.Clock().UTC()
		claims := devClaims{devBuildScope: in.devBuildScope, Issuer: issuer.url, Audience: audience.url, KeyID: c.KeyID,
			Nonce: nonce, Issued: now.Unix(), Expires: now.Add(devDelegationTTL).Unix(), Profile: principal.Profile,
			Device: principal.Device, ProofKey: in.ProofKey, ProofAlg: in.ProofAlg, BridgeRef: principal.BridgeRef}
		body, err := json.Marshal(claims)
		if err != nil {
			devDeny(w, err)
			return
		}
		sig := ed25519.Sign(c.Signer, append([]byte(devProofDomain), body...))
		enc := base64.RawURLEncoding
		devSend(w, map[string]string{"delegation": enc.EncodeToString(body) + "." + enc.EncodeToString(sig)})
	})
}

func devRandom() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

type devTrustedKey struct {
	Public              ed25519.PublicKey
	NotBefore, NotAfter time.Time
}

type devCredentialConfig struct {
	DB               *sql.DB
	Issuer, Audience string
	Keys             map[string]devTrustedKey
	Authority        devCurrentAuthority
	singleDevOrigin  bool
	Clock            func() time.Time
	Meter            func(string, consumption)
	scope            func(context.Context, *sql.Tx, int64, request) (time.Time, error)
}

func (c devCredentialConfig) claims(raw string, now time.Time, checkGrantTTL bool) (devClaims, error) {
	var grant devClaims
	b64, s64, ok := strings.Cut(raw, ".")
	if !ok || len(raw) > 2500 {
		return grant, errDenied
	}
	enc := base64.RawURLEncoding.Strict()
	body, err := enc.DecodeString(b64)
	if err != nil || json.Unmarshal(body, &grant) != nil {
		return grant, errDenied
	}
	sig, err := enc.DecodeString(s64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return grant, errDenied
	}
	key, ok := c.Keys[grant.KeyID]
	if !ok || len(key.Public) != ed25519.PublicKeySize || now.Before(key.NotBefore) || !now.Before(key.NotAfter) ||
		!ed25519.Verify(key.Public, append([]byte(devProofDomain), body...), sig) {
		return grant, errDenied
	}
	nowSec := now.Unix()
	if grant.Issuer != c.Issuer || grant.Audience != c.Audience || !grant.devBuildScope.valid() ||
		!keyRE.MatchString(grant.Profile) || !keyRE.MatchString(grant.Device) ||
		!keyRE.MatchString(grant.Nonce) || !validDevHolder(grant.ProofAlg, grant.ProofKey) ||
		grant.Issued < key.NotBefore.Unix() || grant.Issued > nowSec || grant.Expires <= grant.Issued ||
		grant.Expires > grant.Issued+int64(devDelegationTTL/time.Second) || (checkGrantTTL && nowSec >= grant.Expires) {
		return grant, errDenied
	}
	return grant, nil
}

const devProofP256 = "p256-sha256"

func validDevHolder(alg, wire string) bool {
	if alg == "" {
		return keyRE.MatchString(wire)
	}
	if alg != devProofP256 || len(wire) != 130 || !strings.HasPrefix(wire, "04") {
		return false
	}
	raw, err := hex.DecodeString(wire)
	if err != nil || hex.EncodeToString(raw) != wire {
		return false
	}
	x, y := elliptic.Unmarshal(elliptic.P256(), raw)
	return x != nil && y != nil
}
func verifyDevHolder(alg, wire, message, proof string) bool {
	if !validDevHolder(alg, wire) || len(proof) != 128 {
		return false
	}
	pk, _ := hex.DecodeString(wire)
	sig, err := hex.DecodeString(proof)
	if err != nil {
		return false
	}
	if alg == "" {
		return ed25519.Verify(pk, []byte(message), sig)
	}
	curve := elliptic.P256()
	x, y := elliptic.Unmarshal(curve, pk)
	hashed := sha256.Sum256([]byte(message))
	return ecdsa.Verify(&ecdsa.PublicKey{Curve: curve, X: x, Y: y}, hashed[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
}

func devCredentials(c devCredentialConfig) http.Handler {
	src, dst := parseDevOrigin(c.Issuer), parseDevOrigin(c.Audience)
	enabled := src.url != "" && dst.url != "" && (src != dst || c.singleDevOrigin) && c.DB != nil && c.Authority != nil && len(c.Keys) > 0
	if c.Clock == nil {
		c.Clock = time.Now
	}
	var exchanges, operations limiter
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !enabled || !devHTTP(w, r, dst) {
			devDeny(w, nil)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		var out any
		var err error
		switch r.URL.Path {
		case "/api/v1/services/exchange":
			var in struct {
				Delegation string `json:"delegation"`
				Proof      string `json:"proof"`
			}
			if r.Header.Get("Authorization") != "" || !devRead(w, r, &in, 4096) {
				devDeny(w, nil)
				return
			}
			if !exchanges.allow(in.Delegation, 120) {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			out, err = c.exchange(ctx, in.Delegation, in.Proof)
		case "/api/v1/services/scoped-preflight", "/api/v1/services/scoped-lobby":
			bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "+devCredentialPrefix)
			var in request
			if !ok || !keyRE.MatchString(bearer) || !devRead(w, r, &in, 28<<10) || in.Token != "" {
				devDeny(w, nil)
				return
			}
			if !operations.allow(bearer, 120) {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			out, err = c.scoped(ctx, bearer, r.URL.Path, in)
		default:
			http.NotFound(w, r)
			return
		}
		if err != nil {
			devDeny(w, err)
			return
		}
		devSend(w, out)
	})
}

func (c devCredentialConfig) exchange(ctx context.Context, raw, proof string) (any, error) {
	now := c.Clock().UTC()
	g, err := c.claims(raw, now, true)
	if err != nil {
		return nil, err
	}
	if !verifyDevHolder(g.ProofAlg, g.ProofKey, devProofDomain+raw, proof) {
		return nil, errDenied
	}
	var uid int64
	if preparer, ok := c.Authority.(interface {
		Prepare(context.Context, devClaims) (int64, error)
	}); ok {
		uid, err = preparer.Prepare(ctx, g)
	} else {
		uid, err = c.Authority.Current(ctx, g)
	}
	if err != nil {
		return nil, err
	}
	if uid < 1 {
		return nil, errDenied
	}
	tx, err := c.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	scope := request{Game: g.Game, Version: g.Version, ServiceBuild: g.Hash, Device: g.Device, Slot: *g.Slot}
	at28End, err := c.checkScope(ctx, tx, uid, scope)
	if err != nil {
		return nil, err
	}
	now = c.Clock().UTC()
	expires := minTime(now.Add(devCredentialTTL), at28End, c.Keys[g.KeyID].NotAfter)
	if now.Unix() >= g.Expires || !now.Before(expires) {
		return nil, errDenied
	}
	token, err := devRandom()
	if err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO development_service_credentials
 (credential_digest,delegation_digest,claims,valid_until,replay_until) VALUES($1,$2,jsonb_build_object('delegation',$3::text,'account',$4::bigint),$5,$6)
 ON CONFLICT(delegation_digest) DO NOTHING`, digest(token), digest(g.Issuer+"\x00"+g.Nonce), raw, uid, expires, time.Unix(g.Expires, 0).UTC())
	if err != nil {
		return nil, err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, errDenied
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return map[string]any{"credential": devCredentialPrefix + token, "environment": "development", "expiresAt": expires.Unix(), "profile": g.Profile, "device": g.Device}, nil
}

func (c devCredentialConfig) scoped(ctx context.Context, token, path string, in request) (result, error) {
	var out result
	g, uid, err := c.scopedPrincipal(ctx, token, in)
	if err != nil {
		return out, err
	}
	tx, err := c.DB.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = c.checkScopedCredential(ctx, tx, token, uid, in); err != nil {
		return out, err
	}
	// A normal linked Testers bridge may never acquire arbitrary WASM RPCs.
	// Private multiplayer has its own allowlist and lease-bound route.
	if path == "/api/v1/services/scoped-lobby" && g.BridgeRef != "" {
		return out, errDenied
	}
	in.serviceOp = "lobby"
	if path == "/api/v1/services/scoped-preflight" {
		in.serviceOp = "preflight"
	}
	if err = developmentOperation(ctx, tx, uid, in, &out); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	if out.cost != (consumption{}) && c.Meter != nil {
		c.Meter(in.Game, out.cost)
	}
	return out, nil
}

// Resolve only a still-live credential bound to the exact device, slot,
// artifact and build. Never expose the source account ID or session token.
func (c devCredentialConfig) scopedPrincipal(ctx context.Context, token string, in request) (devClaims, int64, error) {
	var raw string
	var localUID int64
	if err := c.DB.QueryRowContext(ctx, `SELECT claims->>'delegation',(claims->>'account')::bigint FROM development_service_credentials
 WHERE credential_digest=$1 AND valid_until>$2`, digest(token), c.Clock().UTC()).Scan(&raw, &localUID); err != nil {
		return devClaims{}, 0, err
	}
	g, err := c.claims(raw, c.Clock().UTC(), false)
	if err != nil || !g.devBuildScope.matches(in) || in.Device != g.Device {
		return devClaims{}, 0, errDenied
	}
	uid, err := c.Authority.Current(ctx, g)
	if err != nil {
		return devClaims{}, 0, err
	}
	if uid < 1 || uid != localUID {
		return devClaims{}, 0, errDenied
	}
	return g, uid, nil
}

func (c devCredentialConfig) checkScopedCredential(ctx context.Context, tx *sql.Tx, token string, uid int64, in request) (time.Time, error) {
	var expires time.Time
	err := tx.QueryRowContext(ctx, `SELECT valid_until FROM development_service_credentials
 WHERE credential_digest=$1 AND valid_until>$2 AND (claims->>'account')::bigint=$3`,
		digest(token), c.Clock().UTC(), uid).Scan(&expires)
	if err != nil {
		return time.Time{}, err
	}
	at28, err := c.checkScope(ctx, tx, uid, in)
	if err != nil {
		return time.Time{}, err
	}
	return minTime(expires, at28), nil
}

func minTime(a time.Time, rest ...time.Time) time.Time {
	for _, t := range rest {
		if t.Before(a) {
			a = t
		}
	}
	return a
}

func (c devCredentialConfig) checkScope(ctx context.Context, tx *sql.Tx, uid int64, in request) (time.Time, error) {
	if c.scope != nil {
		return c.scope(ctx, tx, uid, in)
	}
	return developmentScopeExpiry(ctx, tx, uid, in)
}
