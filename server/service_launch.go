package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"time"
)

const gameServicesPath = "/api/v1/id/game-services"

// Reuse the authority that already signs/validates AT28 uploads. These
// services need no cross-deployment bridge or new secret. A missing key
// affects only Testers; a conflicting configured pin fails closed.
func serviceTestSigner() ed25519.PublicKey {
	seed, err := testSigningSeed()
	if err != nil {
		return nil
	}
	var fromSeed, pinned ed25519.PublicKey
	if len(seed) == ed25519.SeedSize {
		key := ed25519.NewKeyFromSeed(seed)
		fromSeed = key.Public().(ed25519.PublicKey)
		clear(key)
		clear(seed)
	}
	if os.Getenv("ARCLET_GAME_CLOUD_TEST_PUBLIC_KEY") != "" {
		k, err := fixedKey("ARCLET_GAME_CLOUD_TEST_PUBLIC_KEY")
		if err != nil {
			return nil
		}
		pinned = ed25519.PublicKey(k)
	}
	if len(fromSeed) == 0 {
		return pinned
	}
	if len(pinned) != 0 && !equal(pinned, fromSeed) {
		return nil
	}
	return fromSeed
}

type serviceLaunchRequest struct {
	devBuildScope
	Device    string `json:"device"`
	Token     string `json:"token"`
	Developer bool   `json:"developer,omitempty"`
	Action    string `json:"action"`
	Code      string `json:"code,omitempty"`
	Text      string `json:"text,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

type serviceLaunch struct {
	Build           serviceBuildKey
	AccountID       int64
	Session, Device []byte
	Slot            int
	Job             int64
	Until           time.Time
	input           serviceLaunchRequest
	signer          ed25519.PublicKey
}

func (in serviceLaunchRequest) valid() bool {
	return in.devBuildScope.valid() && keyRE.MatchString(in.Device) && keyRE.MatchString(in.Token) &&
		!(in.Developer && in.LaunchID != 0)
}

// Exact identities are always resolved in the same DB. Require the current
// Arclet ID device pairing separately from build rights; neither a raw digest
// nor a Console realm selector is a player credential. The release digest
// can be public, but private paths additionally check current owner/job rights.
func resolveServiceLaunch(ctx context.Context, tx *sql.Tx, in serviceLaunchRequest, signer ed25519.PublicKey) (serviceLaunch, error) {
	var zero serviceLaunch
	if !in.valid() {
		return zero, errDenied
	}
	session, device := digest(in.Token), digest(in.Device)
	// Never keep the reusable credentials in a service launch or run lease.
	in.Token, in.Device = "", ""
	return resolveServiceProof(ctx, tx, in, session, device, signer)
}

func resolveServiceProof(ctx context.Context, tx *sql.Tx, in serviceLaunchRequest, session, device []byte, signer ed25519.PublicKey) (serviceLaunch, error) {
	var zero serviceLaunch
	if !in.devBuildScope.valid() || len(session) != 32 || len(device) != 32 || (in.Developer && in.LaunchID != 0) {
		return zero, errDenied
	}
	out := serviceLaunch{Session: session, Device: device, Slot: *in.Slot, Job: in.LaunchID, input: in, signer: signer}
	k := serviceBuildKey{in.Game, realmProduction, in.Hash, *in.Version}
	e := tx.QueryRowContext(ctx, `SELECT s.account_id,s.expires FROM sessions s
 JOIN profile_links p ON (p.device,p.slot,p.account_id)=(s.device,s.slot,s.account_id)
 JOIN consoles c ON c.device=s.device AND (NOT $4 OR c.developer_mode AND c.developer_allowed)
 WHERE s.digest=$1 AND s.device=$2 AND s.slot=$3 AND s.expires>statement_timestamp() FOR SHARE OF s,p,c`,
		out.Session, out.Device, out.Slot, in.Developer).Scan(&out.AccountID, &out.Until)
	if e != nil {
		return zero, e
	}
	player := out.AccountID
	if in.Developer {
		e = tx.QueryRowContext(ctx, testPlayerOwner, player).Scan(&player)
	} else if test, err := isTestPlayer(ctx, tx, player); err != nil || test {
		e = errors.Join(err, errDenied)
	}
	if e != nil {
		return zero, e
	}
	switch {
	case in.Developer:
		k.Environment = realmDevelopment
		e = tx.QueryRowContext(ctx, `SELECT b.release_digest FROM service_builds s
 JOIN developer_builds b ON b.project=s.game AND b.version=s.version AND b.release_digest=s.build_sha512
 JOIN developer_projects p ON p.game=s.game AND p.owner_id=$4
 WHERE s.game=$1 AND s.version=$2 AND b.sha512=$3 AND s.environment='development' FOR SHARE OF s,b,p`,
			k.Game, k.Version, k.SHA512, player).Scan(&k.SHA512)
	case in.LaunchID > 0:
		k.Environment = realmTesters
		var permit []byte
		var start, end, jobEnd time.Time
		var owner int64
		var release string
		e = tx.QueryRowContext(ctx, `SELECT b.test_permit,b.test_signed_at,b.test_expires_at,q.expires,p.owner_id,b.release_digest
 FROM commands q JOIN consoles c ON c.device=q.device AND c.owner_id=$4
 JOIN developer_projects p ON p.game=q.game JOIN developer_builds b ON b.project=p.game AND b.sha512=q.build_hash
 JOIN service_builds s ON (s.game,s.version,s.build_sha512)=(b.project,b.version,b.release_digest) AND s.environment='testers'
 WHERE q.game=$1 AND b.version=$2 AND b.sha512=$3 AND q.requester=$4 AND q.device=$5 AND q.id=$6
 AND q.operation='test' AND q.state='running' AND q.expires>statement_timestamp()
 AND (`+testPermitLive+`) FOR SHARE OF q,c,p,b,s`,
			k.Game, k.Version, k.SHA512, out.AccountID, out.Device, out.Job).Scan(&permit, &start, &end, &jobEnd, &owner, &release)
		if e != nil {
			return zero, e
		}
		if _, e = verifyScopedPermit(signer, k.Game, k.SHA512, permit, start, end); e != nil {
			return zero, e
		}
		if owner != out.AccountID {
			var ok bool
			e = tx.QueryRowContext(ctx, `SELECT true FROM developer_testers t JOIN developer_builds b ON b.project=t.project
 WHERE t.project=$1 AND b.sha512=$2 AND t.account_id=$3 AND b.test_shared FOR SHARE OF t,b`,
				k.Game, k.SHA512, out.AccountID).Scan(&ok)
		}
		// Consoles of every target play in one lane; the permit stays per binary.
		k.SHA512 = release
		out.Until = minTime(out.Until, end, jobEnd)
	default:
		// A signed catalog's served digest is the only Store credential.
		// The source upload hash is not an alias unless actually distributed.
		e = tx.QueryRowContext(ctx, `SELECT b.build_sha512 FROM service_store_packages a
 JOIN service_builds b USING(game,environment,build_sha512,version)
 WHERE a.game=$1 AND a.version=$2 AND a.served_sha512=$3 AND a.environment='production' FOR SHARE OF a,b`,
			k.Game, k.Version, k.SHA512).Scan(&k.SHA512)
	}
	if e != nil {
		return zero, e
	}
	if !out.Until.After(time.Now()) {
		return zero, errDenied
	}
	out.Build = k
	return out, nil
}

// Recheck authorization in the consumer's transaction before assigning a
// room/ticket or starting an instance. A purpose, digest or job cannot be
// changed by that transaction. Testers seats must additionally renew a short
// local deadline (bounded by Until) to stop active UDP after revocation.
func (l serviceLaunch) recheck(ctx context.Context, tx *sql.Tx) (serviceLaunch, error) {
	out, e := resolveServiceProof(ctx, tx, l.input, l.Session, l.Device, l.signer)
	if e != nil {
		return serviceLaunch{}, e
	}
	if out.Build != l.Build || out.AccountID != l.AccountID || out.Slot != l.Slot || out.Job != l.Job ||
		!equal(out.Session, l.Session) || !equal(out.Device, l.Device) {
		return serviceLaunch{}, errDenied
	}
	return out, nil
}

// Keep game-control replies small enough for Mono. The regular identity
// result also contains unrelated fields and can grow independently.
type serviceLobbyReply struct {
	Code string `json:"code"`
}

type serviceGameReply struct {
	Instance  *playerInstance    `json:"instance,omitempty"`
	Queue     *queueReply        `json:"queue,omitempty"`
	Lobby     *serviceLobbyReply `json:"lobby,omitempty"`
	Code      string             `json:"code,omitempty"`
	Ticket    string             `json:"ticket,omitempty"`
	MatchHost string             `json:"matchHost,omitempty"`
	MatchPort int                `json:"matchPort,omitempty"`
}

func scopedControlReply(v result) serviceGameReply {
	out := serviceGameReply{Instance: v.Instance, Queue: v.Queue, Code: v.Code,
		Ticket: v.Ticket, MatchHost: v.MatchHost, MatchPort: v.MatchPort}
	if v.Lobby != nil {
		out.Lobby = &serviceLobbyReply{Code: v.Lobby.Code}
	}
	return out
}

type serviceGameDispatcher func(context.Context, serviceLaunch, request) (result, error)

// Native/Studio internal control path. Do not mount until all admitted
// operations enforce the verified tuple and live Testers lease at the hub.
func gameServicesHTTP(db *sql.DB, signer ed25519.PublicKey, dispatch serviceGameDispatcher) http.HandlerFunc {
	var budget limiter
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" || r.URL.RawQuery != "" ||
			r.URL.ForceQuery || r.Header.Get("Sec-Fetch-Site") == "cross-site" || r.Header.Get("Cookie") != "" ||
			r.Header.Get("Authorization") != "" || dispatch == nil {
			gameCloudError(w, 403, "denied")
			return
		}
		var in serviceLaunchRequest
		if !devRead(w, r, &in, 2048) || !in.valid() {
			gameCloudError(w, 400, "invalid_service_launch")
			return
		}
		// Use a narrow allowlist, with no reset/save, arbitrary game RPC, or
		// legacy unscoped Sessions path. Launch metadata is not copied into
		// the action request a game worker can interpret.
		operation := request{Game: in.Game, Version: in.Version, Action: in.Action, Code: in.Code, Text: in.Text, Detail: in.Detail}
		if !validPrivateMultiplayerAction(operation) {
			gameCloudError(w, 403, "denied")
			return
		}
		if !budget.allow(in.Token, 120) {
			gameCloudError(w, 429, "busy")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		tx, e := db.BeginTx(ctx, nil)
		if e != nil {
			gameCloudError(w, 503, "unavailable")
			return
		}
		defer tx.Rollback()
		launch, e := resolveServiceLaunch(ctx, tx, in, signer)
		if e == nil {
			e = tx.Commit()
		}
		if e != nil {
			serviceLaunchError(w, e)
			return
		}
		out, e := dispatch(ctx, launch, operation)
		if e != nil {
			serviceLaunchError(w, e)
			return
		}
		gameCloudJSON(w, 200, scopedControlReply(out))
	}
}

func serviceLaunchError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errDenied), errors.Is(err, sql.ErrNoRows), errors.Is(err, errInstanceDenied):
		gameCloudError(w, 403, "launch_denied")
	case errors.Is(err, errInstanceQuota):
		gameCloudError(w, 429, "service_quota")
	case errors.Is(err, errConflict), errors.Is(err, errQueueUnavailable), errors.Is(err, errInstanceStopped):
		gameCloudError(w, 409, "service_conflict")
	default:
		gameCloudError(w, 503, "service_unavailable")
	}
}
