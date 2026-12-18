package main

// Candidate only; not wired into the main process. It authorizes normal
// linked Testers launches without copying Production sessions/profiles to Dev.
import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

const bridgeCurrentPath = "/internal/v1/development/current"

type prodBridgeAuthority struct {
	db          *sql.DB
	attestation ed25519.PublicKey
	seal, alias []byte
	audience    string
}

type prodActor struct {
	uid           int64
	device        []byte // hashed installation key, remains in Production
	permit        []byte
	start, end    time.Time
	bytes         int
	architectures string
	policy        uint32
}

// A running command is the OS-visible trusted private-install channel;
// do NOT treat a Store catalog match, an arbitrary device game id, or a
// reviewer-only download right as permission to use Development runtime.
func (a prodBridgeAuthority) actor(ctx context.Context, session []byte, s devBuildScope) (prodActor, error) {
	var out prodActor
	if a.db == nil || !s.valid() || s.LaunchID < 1 || len(session) != 32 {
		return out, errDenied
	}
	err := a.db.QueryRowContext(ctx, `SELECT s.account_id,s.device,b.test_permit,b.test_signed_at,b.test_expires_at,b.bytes,b.architectures,b.policy
 FROM sessions s JOIN profile_links l ON l.device=s.device AND l.slot=s.slot AND l.account_id=s.account_id
 JOIN consoles c ON c.device=s.device AND c.owner_id=s.account_id
 JOIN commands q ON q.device=s.device AND q.requester=s.account_id
 JOIN developer_projects p ON p.game=q.game
 JOIN developer_builds b ON b.project=q.game AND b.sha512=q.build_hash
 WHERE s.digest=$1 AND s.slot=$2 AND s.expires>statement_timestamp()
 AND q.id=$3 AND q.operation='test' AND q.state='running' AND q.expires>statement_timestamp()
 AND q.game=$4 AND b.version=$5 AND b.sha512=$6 AND b.policy<>0
 AND (p.owner_id=s.account_id OR (b.test_shared AND EXISTS(
 SELECT FROM developer_testers t WHERE t.project=b.project AND t.account_id=s.account_id)))
 AND (`+testPermitLive+`)`, session, *s.Slot, s.LaunchID, s.Game, *s.Version, s.Hash).
		Scan(&out.uid, &out.device, &out.permit, &out.start, &out.end, &out.bytes, &out.architectures, &out.policy)
	if err != nil {
		return out, err
	}
	_, err = verifyScopedPermit(a.attestation, s.Game, s.Hash, out.permit, out.start, out.end)
	return out, err
}

func (a prodBridgeAuthority) secretBox() (cipher.AEAD, error) {
	if len(a.seal) != 32 || len(a.alias) != 32 || equal(a.alias, a.seal) || parseDevOrigin(a.audience).url == "" {
		return nil, errDenied
	}
	block, err := aes.NewCipher(a.seal)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (a prodBridgeAuthority) subject(kind, value string) string {
	h := hmac.New(sha256.New, a.alias)
	fmt.Fprintf(h, "arclet-dev-bridge:v1\x00%s\x00%s\x00%s", a.audience, kind, value)
	return hex.EncodeToString(h.Sum(nil))
}
func (a prodBridgeAuthority) scopeAD(s devBuildScope) []byte {
	return []byte(fmt.Sprintf("arclet-dev-bridge:v1\x00%s\x00%d\x00%d\x00%s\x00%d\x00%s",
		a.audience, s.LaunchID, *s.Slot, s.Game, *s.Version, s.Hash))
}

func (a prodBridgeAuthority) Authorize(ctx context.Context, bearer string, in devIssueRequest) (devPrincipal, error) {
	if !keyRE.MatchString(bearer) || !keyRE.MatchString(in.Device) || in.ProofAlg != devProofP256 || !validDevHolder(in.ProofAlg, in.ProofKey) {
		return devPrincipal{}, errDenied
	}
	box, err := a.secretBox()
	if err != nil {
		return devPrincipal{}, err
	}
	session := digest(bearer)
	actor, err := a.actor(ctx, session, in.devBuildScope)
	if err != nil {
		return devPrincipal{}, err
	}
	if !equal(actor.device, digest(in.Device)) {
		return devPrincipal{}, errDenied
	}
	ref := base64.RawURLEncoding.EncodeToString(box.Seal(nil, nil, session, a.scopeAD(in.devBuildScope)))
	return devPrincipal{Profile: a.subject("profile", fmt.Sprint(actor.uid)), Device: a.subject("device", hex.EncodeToString(actor.device)), BridgeRef: ref}, nil
}

func (a prodBridgeAuthority) checkCurrent(ctx context.Context, g devClaims) (prodActor, error) {
	if !g.devBuildScope.valid() || g.LaunchID < 1 || g.Audience != a.audience ||
		!keyRE.MatchString(g.Device) || !keyRE.MatchString(g.Profile) || g.ProofAlg != devProofP256 || len(g.BridgeRef) > 128 {
		return prodActor{}, errDenied
	}
	box, err := a.secretBox()
	if err != nil {
		return prodActor{}, err
	}
	opaque, err := base64.RawURLEncoding.Strict().DecodeString(g.BridgeRef)
	if err != nil {
		return prodActor{}, errDenied
	}
	session, err := box.Open(nil, nil, opaque, a.scopeAD(g.devBuildScope))
	if err != nil {
		return prodActor{}, errDenied
	}
	defer clear(session)
	actor, err := a.actor(ctx, session, g.devBuildScope)
	if err != nil {
		return prodActor{}, err
	}
	if g.Profile != a.subject("profile", fmt.Sprint(actor.uid)) || g.Device != a.subject("device", hex.EncodeToString(actor.device)) {
		return prodActor{}, errDenied
	}
	return actor, nil
}

// Dedicated internal origin/endpoint. Presenting a network cert does not by
// itself grant an application operation: only current checks may be requested.
func (a prodBridgeAuthority) readHandler(origin devOrigin, spki [32]byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !devHTTP(w, r, origin) || r.URL.Path != bridgeCurrentPath || r.Header.Get("Authorization") != "" ||
			len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 ||
			sha256.Sum256(r.TLS.PeerCertificates[0].RawSubjectPublicKeyInfo) != spki {
			devDeny(w, nil)
			return
		}
		var g devClaims
		if !devRead(w, r, &g, 4096) {
			devDeny(w, nil)
			return
		}
		actor, err := a.checkCurrent(r.Context(), g)
		if err != nil {
			devDeny(w, err)
			return
		}
		if r.Header.Get("X-Arclet-Bridge-Metadata") == "1" {
			packet := metadataProjection{Game: g.Game, Version: *g.Version, Hash: g.Hash, Permit: actor.permit,
				Start: actor.start, End: actor.end, Bytes: actor.bytes, Architectures: actor.architectures, Policy: actor.policy}
			devSend(w, packet)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

type devBridgeAuthority struct {
	db               *sql.DB
	issuer           string
	client           *http.Client      // only mTLS transport with trusted roots and fixed origin; no cookies
	autoMetadata     ed25519.PublicKey // optional P-256 bridge only
	allowPrivateWASM bool              // only the future dedicated multiplayer mount can opt in; never Cloud Data

}

func (a devBridgeAuthority) verify(ctx context.Context, g devClaims, metadata bool) (*http.Response, error) {
	if a.db == nil || a.client == nil || parseDevOrigin(a.issuer).url == "" || g.ProofAlg != devProofP256 ||
		g.LaunchID < 1 || g.BridgeRef == "" || !keyRE.MatchString(g.Profile) {
		return nil, errDenied
	}
	raw, err := json.Marshal(g)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.issuer+bridgeCurrentPath, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if metadata {
		req.Header.Set("X-Arclet-Bridge-Metadata", "1")
	}
	// Avoid mutating the caller's client and reject all cross-origin redirects.
	c := *a.client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.Jar = nil
	c.Timeout = 2 * time.Second
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// Initial grant consumption may project metadata/subject only during exchange.
func (a devBridgeAuthority) Prepare(ctx context.Context, g devClaims) (int64, error) {
	if len(a.autoMetadata) == 0 {
		return a.Current(ctx, g)
	}
	res, err := a.verify(ctx, g, true)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return 0, errDenied
	}
	return a.applyProjection(ctx, g, res.Body)
}

// Runtime check is read-only on both deployments; without a current allow
// from the source or a local project still opted in, data work cannot proceed.
func (a devBridgeAuthority) Current(ctx context.Context, g devClaims) (int64, error) {
	res, err := a.verify(ctx, g, false)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != 204 {
		return 0, errDenied
	}
	var uid int64
	if len(a.autoMetadata) > 0 {
		err = a.db.QueryRowContext(ctx, `SELECT s.actor_id FROM development_bridge_subjects s
 JOIN development_bridge_projects p ON p.game=$2 AND p.enabled WHERE s.profile_alias=$1`, g.Profile, g.Game).Scan(&uid)
	} else {
		err = a.db.QueryRowContext(ctx, "SELECT actor_id FROM development_bridge_subjects WHERE profile_alias=$1", g.Profile).Scan(&uid)
	}
	return uid, err
}

// Must be set only on the dedicated bridge receiver, where Current checks
// the authoritative owner's/tester's rights remotely on every operation.
func bridgeRegistrationScope(pub ed25519.PublicKey) func(context.Context, *sql.Tx, int64, request) (time.Time, error) {
	return func(ctx context.Context, tx *sql.Tx, _ int64, in request) (time.Time, error) {
		if in.Version == nil || !buildHash.MatchString(in.ServiceBuild) || !projectID.MatchString(in.Game) {
			return time.Time{}, errDenied
		}
		var permit []byte
		var start, end time.Time
		err := tx.QueryRowContext(ctx, `SELECT b.test_permit,b.test_signed_at,b.test_expires_at
 FROM development_modules d JOIN developer_builds b ON b.project=d.game AND b.sha512=d.sha512 AND b.version=d.version
 JOIN session_policy s ON s.game=d.game AND s.version=d.version
 WHERE d.game=$1 AND d.version=$2 AND d.sha512=$3 AND (`+testPermitLive+`)`,
			in.Game, *in.Version, in.ServiceBuild).Scan(&permit, &start, &end)
		if err != nil {
			return time.Time{}, err
		}
		return verifyScopedPermit(pub, in.Game, in.ServiceBuild, permit, start, end)
	}
}
