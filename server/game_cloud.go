package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

const gameCloudLaunchPath = "/api/v1/id/cloud-data-launch"
const gameCloudFilesPath = "/api/v1/cloud-data/files/"
const gameCloudDBPath = "/api/v1/cloud-data/database/"
const gameCloudOwnerPath = "/api/v1/developer/cloud-data/{game}"
const gameCloudToken = "cd1."
const gameCloudInlet = "X-Arclet-Cloud-Transport"
const gameCloudSeconds = 120

// compatibility is canonical data derived by the uploader from exact package
// bytes. The exact build association is later rechecked, not client hints.
const gameCloudSDK = `CASE WHEN b.compatibility->>'sdk_version' ~ '^\d{1,5}\.\d{1,5}\.\d{1,5}$'
 THEN string_to_array(b.compatibility->>'sdk_version','.')::int[]>=ARRAY[0,2,1] ELSE false END`
const gameCloudFeature = gameCloudSDK + " AND b.compatibility->'permissions' ? 'cloud-database'"
const gameCloudFilesFeature = gameCloudSDK + " AND b.compatibility->'permissions' ? 'cloud-files'"

func gameCloudKind(raw string) string {
	if raw == "" {
		return "database"
	}
	return raw
}

type gameCloudConfig struct {
	db           *sql.DB
	host         string
	proxy        netip.Addr
	proxyKey     string
	projects     map[string]bool // immutable, exactly scoped, no global allow
	signer       ed25519.PublicKey
	catalog      achievementCatalogReader
	modules      *moduleCache
	moduleSlots  chan struct{}     // calls that may hold a database connection at once
	filesInspect clouddata.Inspect // nil without files storage
	blobs        *clouddata.Blobs
}

func mountConfiguredGameCloud(db *sql.DB, mux *http.ServeMux, install ...func(gameCloudConfig)) error {
	if !flagEnabled("ARCLET_ENABLE_GAME_CLOUD_DATA") {
		return nil
	}
	if os.Getenv("ARCLET_ENV") != "production" {
		return errors.New("Cloud Data game service requires the primary deployment")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var ready bool
	if err := db.QueryRowContext(ctx, `SELECT current_database()='arclet' AND to_regclass('arclet_game_cloud.game_access') IS NOT NULL AND to_regclass('arclet_game_cloud.game_leases') IS NOT NULL AND to_regclass('arclet_game_cloud.cd_collections') IS NOT NULL AND to_regclass('arclet_game_cloud.cd_objects') IS NOT NULL AND EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid=to_regclass('arclet_game_cloud.game_leases') AND attname='kind' AND NOT attisdropped) AND EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid=to_regclass('arclet_game_cloud.cd_collections') AND attname='used_bytes' AND NOT attisdropped)`).Scan(&ready); err != nil || !ready {
		return errors.New("Cloud Data primary schema missing")
	}
	pin, e := fixedKey("ARCLET_GAME_CLOUD_TEST_PUBLIC_KEY")
	if e != nil {
		return errors.New("Cloud Data AT28 verification pin missing")
	}
	cfg := gameCloudConfig{db: db, host: parseDevOrigin(arcletProductionOrigin).host, signer: ed25519.PublicKey(pin), catalog: readAchievementCatalog, modules: &moduleCache{}, moduleSlots: make(chan struct{}, 6)}
	cfg.filesInspect, e = configuredCloudFilesInspect()
	if e != nil {
		return e
	}
	if cfg.blobs, e = cloudFilesStorage(""); e != nil {
		return e
	}
	if cfg.blobs == nil {
		cfg.filesInspect = nil
		log.Print("Cloud Files are off: ARCLET_FILES_DIR is not set")
	} else {
		moving, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if e = cfg.blobs.Import(moving, db); e != nil {
			return fmt.Errorf("Cloud Files storage: %w", e)
		}
		go sweepCloudFiles(db, cfg.blobs)
	}
	cfg.proxyKey = os.Getenv("ARCLET_GAME_CLOUD_PROXY_KEY")
	if raw := os.Getenv("ARCLET_GAME_CLOUD_PROXY_IP"); raw != "" {
		cfg.proxy, e = netip.ParseAddr(raw)
		cfg.proxy = cfg.proxy.Unmap()
		if e != nil || cfg.proxy.Zone() != "" || !(cfg.proxy.IsPrivate() || cfg.proxy.IsLoopback()) ||
			!keyRE.MatchString(cfg.proxyKey) || cfg.proxyKey == strings.Repeat("0", 64) {
			return errors.New("Cloud Data authenticated ingress not configured")
		}
	} else if cfg.proxyKey != "" {
		return errors.New("Cloud Data proxy key requires a pinned proxy IP")
	}
	if e := mountGameCloud(mux, cfg); e != nil {
		return e
	}
	for _, set := range install {
		set(cfg)
	}
	return nil
}

func mountGameCloud(mux *http.ServeMux, cfg gameCloudConfig) error {
	if mux == nil || cfg.db == nil || cfg.host == "" || len(cfg.signer) != ed25519.PublicKeySize || cfg.catalog == nil {
		return errDenied
	}
	api, e := clouddata.NewGameCloudAPI(cfg.db, cfg.verify, cfg.filesInspect, cfg.blobs)
	if e != nil {
		return e
	}
	busy := make(chan struct{}, 4)
	var issueBudget limiter
	mux.HandleFunc("POST "+gameCloudLaunchPath, func(w http.ResponseWriter, r *http.Request) {
		if !cfg.transport(r) || !gameCloudNative(r) {
			gameCloudError(w, 403, "denied")
			return
		}
		if r.ContentLength > 1024 {
			gameCloudError(w, 413, "too_large")
			return
		}
		if gameCloudHeader(r, "Content-Type") != "application/json" || len(r.Header.Values("Content-Encoding")) != 0 {
			gameCloudError(w, 415, "type")
			return
		}
		if !gameCloudPayload(r, 1024) {
			gameCloudError(w, 400, "invalid")
			return
		}
		if !issueBudget.allow(gameCloudHeader(r, "Authorization"), 120) {
			gameCloudError(w, 429, "busy")
			return
		}
		select {
		case busy <- struct{}{}:
			defer func() { <-busy }()
		default:
			gameCloudError(w, 429, "busy")
			return
		}
		cfg.launch(w, r)
	})
	player := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !cfg.transport(r) || !gameCloudNative(r) {
			gameCloudError(w, 403, "denied")
			return
		}
		api.ServeHTTP(w, r)
	})
	mux.Handle(gameCloudDBPath, player)
	if cfg.filesInspect != nil {
		mux.Handle(gameCloudFilesPath, player)
	}
	fileRequests := make(chan struct{}, 2)
	mux.HandleFunc("POST "+gameCloudOwnerPath, func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Values("Arclet-Console-Files")) != 0 || len(r.Header.Values("Arclet-Console-Documents")) != 0 {
			cfg.ownerObjectsHTTP(w, r, fileRequests)
			return
		}
		cfg.ownerHTTP(w, r)
	})
	return nil
}

func (cfg gameCloudConfig) transport(r *http.Request) bool {
	if !(r.Host == cfg.host || website.api != "" && r.Host == website.api) || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.EscapedPath() != r.URL.Path {
		return false
	}
	// HTTP is permitted only from the exact proxy peer and with a private
	// per-route marker injected by that HTTPS vhost. X-Forwarded-Proto alone
	// never confers trust; no generic trust middleware reads it.
	if r.TLS != nil {
		return true
	}
	host, _, e := net.SplitHostPort(r.RemoteAddr)
	if e != nil || !cfg.proxy.IsValid() || !keyRE.MatchString(cfg.proxyKey) {
		return false
	}
	ip, e := netip.ParseAddr(host)
	mark := r.Header.Values(gameCloudInlet)
	return e == nil && ip.Unmap() == cfg.proxy && len(mark) == 1 &&
		subtle.ConstantTimeCompare([]byte(mark[0]), []byte(cfg.proxyKey)) == 1
}

// ownPage accepts the Console served by this host or by the website.
func (cfg gameCloudConfig) ownPage(r *http.Request) bool {
	return website.trusted(r) || r.Host == cfg.host && gameCloudHeader(r, "Origin") == "https://"+cfg.host
}
func gameCloudHeader(r *http.Request, name string) string {
	h := r.Header.Values(name)
	if len(h) != 1 {
		return ""
	}
	return h[0]
}
func gameCloudNative(r *http.Request) bool {
	return len(r.Header.Values("Cookie")) == 0 && len(r.Header.Values("Origin")) == 0 &&
		len(r.Header.Values("Sec-Fetch-Site")) == 0
}
func gameCloudPayload(r *http.Request, max int64) bool {
	return r.ContentLength > 0 && r.ContentLength <= max && len(r.TransferEncoding) == 0 &&
		len(r.Header.Values("Content-Encoding")) == 0 && gameCloudHeader(r, "Content-Type") == "application/json"
}

// These wire structs use only top-level scalar fields. Reject repeated fields
// as well as unknown fields, trailing documents and invalid encoding.
func gameCloudDecode(w http.ResponseWriter, r *http.Request, target any) bool {
	return gameCloudDecodeLimit(w, r, target, 1024)
}

func gameCloudDecodeLimit(w http.ResponseWriter, r *http.Request, target any, max int64) bool {
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, max))
	if e != nil || !utf8.Valid(raw) || int64(len(raw)) != r.ContentLength {
		return false
	}
	first := json.NewDecoder(bytes.NewReader(raw))
	tok, e := first.Token()
	if e != nil || tok != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for first.More() {
		tok, e = first.Token()
		key, ok := tok.(string)
		var value json.RawMessage
		if e != nil || !ok || seen[strings.ToLower(key)] || first.Decode(&value) != nil {
			return false
		}
		seen[strings.ToLower(key)] = true
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(target) == nil && d.Decode(new(any)) == io.EOF
}
func gameCloudJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if status == 429 {
		w.Header().Set("Retry-After", "1")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func gameCloudError(w http.ResponseWriter, status int, code string) {
	gameCloudJSON(w, status, map[string]string{"error": code})
}

// The unprefixed session is used only to mint a scoped lease, never on a data request.
type gameCloudLaunch struct {
	Game      string `json:"game"`
	Version   *int   `json:"version"`
	SHA512    string `json:"sha512"`
	Device    string `json:"device"`
	Slot      *int   `json:"slot"`
	Job       *int64 `json:"job"`
	Developer bool   `json:"developer,omitempty"`
	Kind      string `json:"kind,omitempty"`
}

func (a gameCloudLaunch) valid() bool {
	return (gameCloudKind(a.Kind) == "database" || a.Kind == "files") && projectID.MatchString(a.Game) && a.Version != nil && *a.Version > 0 && *a.Version <= 0xffffff &&
		buildHash.MatchString(a.SHA512) && keyRE.MatchString(a.Device) &&
		a.Slot != nil && *a.Slot >= 0 && *a.Slot <= 3 && a.Job != nil && *a.Job >= 0 && (!a.Developer || *a.Job == 0)
}

type gameCloudLease struct {
	realm, game, public, private, kind string
	slot, version                      int
	job, review                        sql.NullInt64
	expiry                             time.Time
	epoch                              int64
	session, device                    []byte
	uid                                int64
}

// Signed catalog only, via fixed first-party fetcher. A nonzero review ID
// links the *public* served digest of any target to the private release. No signing key or URL comes from the device.
func (a gameCloudLaunch) storeTarget(g catalogGame) bool {
	n := *a.Version
	if g.ID != a.Game || g.Version != fmt.Sprintf("%d.%d.%d", n>>16, n>>8&255, n&255) || g.ReviewID <= 0 {
		return false
	}
	for _, p := range g.Targets {
		if p.SHA512 == a.SHA512 && p.Size > 0 {
			return true
		}
	}
	return false
}
func (cfg gameCloudConfig) launch(w http.ResponseWriter, r *http.Request) {
	bearer, ok := strings.CutPrefix(gameCloudHeader(r, "Authorization"), "Bearer ")
	if !ok || !keyRE.MatchString(bearer) {
		gameCloudError(w, 401, "launch_required")
		return
	}
	var in gameCloudLaunch
	if !gameCloudDecode(w, r, &in) || !in.valid() {
		gameCloudError(w, 400, "invalid")
		return
	}
	if in.Kind == "files" && cfg.filesInspect == nil {
		gameCloudError(w, 403, "denied")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 13*time.Second)
	defer cancel()
	a := gameCloudLease{kind: gameCloudKind(in.Kind), game: in.Game, version: *in.Version, public: in.SHA512, private: in.SHA512,
		session: digest(bearer), device: digest(in.Device), slot: *in.Slot, realm: "testers"}
	if in.Developer {
		// This is an intent, not an authority: bind it to the paired owner or granted Development player
		// and exact inspected private upload before granting any access.
		a.realm = "development"
	} else if *in.Job == 0 {
		a.realm = "production"
	} else {
		a.job = sql.NullInt64{Int64: *in.Job, Valid: true}
	}

	// Prevent anonymous callers and games without owner-enabled access from invoking catalog
	// fetch. Nothing leaves the same first-party trust chain.
	pre, e := cfg.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		gameCloudError(w, 503, "unavailable")
		return
	}
	e = cfg.gameCloudIdentity(ctx, pre, &a, "")
	_ = pre.Rollback()
	if e != nil {
		cloudLaunchFailure(w, e)
		return
	}
	if a.realm == "production" {
		g, err := cfg.catalog(ctx, a.game)
		if errors.Is(err, errStoreNotFound) {
			gameCloudError(w, 403, "denied")
			return
		}
		if err != nil {
			gameCloudError(w, 503, "unavailable")
			return
		}
		if !in.storeTarget(g) {
			gameCloudError(w, 403, "denied")
			return
		}
		a.review, a.private = sql.NullInt64{Int64: g.ReviewID, Valid: true}, g.SourceDigest
	}
	tx, e := cfg.db.BeginTx(ctx, nil)
	if e != nil {
		gameCloudError(w, 503, "unavailable")
		return
	}
	defer tx.Rollback()
	if e = cfg.gameCloudIdentity(ctx, tx, &a, " FOR SHARE"); e == nil {
		e = cfg.gameCloudPublication(ctx, tx, &a, " FOR SHARE")
	}
	if e != nil {
		cloudLaunchFailure(w, e)
		return
	}
	raw := secret(32)
	expires := minTime(time.Now().Add(gameCloudSeconds*time.Second), a.expiry)
	if !expires.After(time.Now()) {
		gameCloudError(w, 403, "denied")
		return
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO arclet_game_cloud.game_leases(lease,session,environment,game,epoch,version,sha512,private_sha512,review,job,valid_until,kind)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
 ON CONFLICT(session,kind) DO UPDATE SET lease=excluded.lease,environment=excluded.environment,game=excluded.game,epoch=excluded.epoch,
 version=excluded.version,sha512=excluded.sha512,private_sha512=excluded.private_sha512,review=excluded.review,job=excluded.job,valid_until=excluded.valid_until`, digest(raw), a.session, a.realm, a.game, a.epoch, a.version, a.public, a.private, a.review, a.job, expires, a.kind)
	if e == nil {
		e = tx.Commit()
	}
	if e != nil {
		cloudLaunchFailure(w, e)
		return
	}
	remaining := int(time.Until(expires).Seconds())
	gameCloudJSON(w, 200, map[string]any{"credential": gameCloudToken + raw, "expiresIn": max(0, remaining)})
}
func cloudLaunchFailure(w http.ResponseWriter, e error) {
	if errors.Is(e, sql.ErrNoRows) || errors.Is(e, errDenied) {
		gameCloudError(w, 403, "denied")
		return
	}
	gameCloudError(w, 503, "unavailable")
}

func (cfg gameCloudConfig) gameCloudIdentity(ctx context.Context, tx *sql.Tx, a *gameCloudLease, lock string) error {
	var identityExpiry time.Time
	e := tx.QueryRowContext(ctx, `SELECT s.account_id,s.expires,CASE WHEN $6='files' THEN a.files_epoch ELSE a.epoch END FROM public.sessions s
 JOIN public.profile_links p ON p.device=s.device AND p.slot=s.slot AND p.account_id=s.account_id
 JOIN public.consoles c ON c.device=s.device AND ($4<>'development' OR c.developer_mode AND c.developer_allowed)
 JOIN arclet_game_cloud.game_access a ON a.environment=$4 AND a.game=$5 AND CASE WHEN $6='files' THEN a.files_enabled ELSE a.enabled END
 WHERE s.digest=$1 AND s.slot=$2 AND s.device=$3 AND s.expires>statement_timestamp()`+lock, a.session, a.slot, a.device, a.realm, a.game, a.kind).Scan(&a.uid, &identityExpiry, &a.epoch)
	if e != nil {
		return e
	}
	if a.expiry.IsZero() {
		a.expiry = identityExpiry
	} else if identityExpiry.Before(a.expiry) {
		a.expiry = identityExpiry
	}
	return nil
}
func (cfg gameCloudConfig) gameCloudPublication(ctx context.Context, tx *sql.Tx, a *gameCloudLease, lock string) error {
	feature := gameCloudFeature
	if a.kind == "files" {
		feature = gameCloudFilesFeature
	}
	if a.realm == "development" && !a.job.Valid && !a.review.Valid && a.public == a.private {
		var owner int64
		err := tx.QueryRowContext(ctx, `SELECT p.owner_id FROM public.developer_builds b JOIN public.developer_projects p ON p.game=b.project
 WHERE b.project=$1 AND b.version=$2 AND b.sha512=$3 AND `+feature+lock, a.game, a.version, a.private).Scan(&owner)
		if err != nil || owner == a.uid {
			return err
		}
		var developer int64
		if err = tx.QueryRowContext(ctx, testPlayerOwner, a.uid).Scan(&developer); err != nil || developer == owner {
			return err
		}
		if a.kind != "database" {
			return errDenied
		}
		// Recheck on issuance and every use, locking the grant through mutations.
		var granted bool
		return tx.QueryRowContext(ctx, `SELECT true FROM public.developer_database_players
 WHERE project=$1 AND account_id=$2 AND granted_by=$3`+lock, a.game, a.uid, owner).Scan(&granted)
	}
	if test, err := isTestPlayer(ctx, tx, a.uid); err != nil || test {
		return errors.Join(err, errDenied)
	}
	if a.realm == "production" && !a.job.Valid && a.review.Valid {
		var ok bool
		return tx.QueryRowContext(ctx, `SELECT true FROM public.developer_builds b JOIN public.developer_submissions s ON s.project=b.project AND s.sha512=b.release_digest
 WHERE b.project=$1 AND b.version=$2 AND b.release_digest=$3 AND s.id=$4 AND NOT s.listing_only AND s.status='published' AND `+feature+lock, a.game, a.version, a.private, a.review).Scan(&ok)
	}
	if a.realm != "testers" || a.review.Valid || !a.job.Valid || a.public != a.private {
		return errDenied
	}
	var permit []byte
	var start, end, jobEnd time.Time
	var owner int64
	e := tx.QueryRowContext(ctx, `SELECT b.test_permit,b.test_signed_at,b.test_expires_at,q.expires,p.owner_id
 FROM public.commands q JOIN public.consoles c ON c.device=q.device AND c.owner_id=$4
 JOIN public.developer_projects p ON p.game=q.game JOIN public.developer_builds b ON b.project=p.game AND b.sha512=q.build_hash
 WHERE q.game=$1 AND b.version=$2 AND b.sha512=$3 AND q.requester=$4 AND q.device=$5 AND q.id=$6
 AND q.operation='test' AND q.state='running' AND q.expires>statement_timestamp()
 AND b.test_permit IS NOT NULL AND b.test_signed_at<=statement_timestamp() AND b.test_expires_at>statement_timestamp() AND `+feature+lock,
		a.game, a.version, a.private, a.uid, a.device, a.job).Scan(&permit, &start, &end, &jobEnd, &owner)
	if e != nil {
		return e
	}
	if _, err := verifyScopedPermit(cfg.signer, a.game, a.private, permit, start, end); err != nil {
		return errDenied
	}
	if owner != a.uid {
		// Reviewer-only access is deliberately not a gameplay entitlement.
		var ok bool
		if e = tx.QueryRowContext(ctx, `SELECT true FROM public.developer_testers t JOIN public.developer_builds b ON b.project=t.project
 WHERE t.project=$1 AND b.sha512=$2 AND t.account_id=$3 AND b.test_shared`+lock, a.game, a.private, a.uid).Scan(&ok); e != nil {
			return e
		}
	}
	a.expiry = minTime(a.expiry, end, jobEnd)
	return nil
}
func (cfg gameCloudConfig) verify(ctx context.Context, tx *sql.Tx, token string) (clouddata.Launch, error) {
	raw, ok := strings.CutPrefix(token, gameCloudToken)
	if !ok || !keyRE.MatchString(raw) {
		return clouddata.Launch{}, errDenied
	}
	return cfg.verifyCloudLaunch(ctx, tx, "lease", digest(raw))
}

func (cfg gameCloudConfig) verifyCloudLaunch(ctx context.Context, tx *sql.Tx, source string, key []byte) (clouddata.Launch, error) {
	var out clouddata.Launch
	where := "l.lease=$1 AND l.valid_until>statement_timestamp()"
	if source == "session" {
		// A server call needs only the build that this session last opened
		// Database or Files with. The short term of that lease limits a bearer
		// token; here every right behind it is checked again below.
		where = "l.session=$1 AND l.valid_until>statement_timestamp()-interval '1 day'"
	} else if source != "lease" {
		return out, errDenied
	}
	lock := ""
	if tx == nil {
		var e error
		tx, e = cfg.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
		if e != nil {
			return out, e
		}
		defer tx.Rollback()
	} else {
		var writable bool
		if e := tx.QueryRowContext(ctx, "SELECT NOT current_setting('transaction_read_only')::boolean").Scan(&writable); e != nil {
			return out, e
		}
		if writable {
			lock = " FOR SHARE"
		}
	}
	var a gameCloudLease
	var epoch int64
	var fingerprint []byte
	e := tx.QueryRowContext(ctx, `SELECT l.lease,l.session,s.device,s.slot,l.environment,l.game,l.epoch,l.version,l.sha512,l.private_sha512,l.review,l.job,l.valid_until,l.kind
 FROM arclet_game_cloud.game_leases l JOIN public.sessions s ON s.digest=l.session
 WHERE `+where+` ORDER BY l.valid_until DESC LIMIT 1`+lock, key).Scan(
		&fingerprint, &a.session, &a.device, &a.slot, &a.realm, &a.game, &epoch, &a.version, &a.public, &a.private, &a.review, &a.job, &a.expiry, &a.kind)
	if e != nil {
		return out, e
	}
	if source == "session" {
		a.expiry = time.Time{} // derived again from the current rights
	}
	if a.kind == "files" && cfg.filesInspect == nil {
		return out, errDenied
	}
	if e = cfg.gameCloudIdentity(ctx, tx, &a, lock); e != nil {
		return out, e
	}
	if a.epoch != epoch {
		return out, errDenied
	}
	if e = cfg.gameCloudPublication(ctx, tx, &a, lock); e != nil {
		return out, e
	}
	if !a.expiry.After(time.Now()) {
		return out, errDenied
	}
	out.Channel = "test"
	if a.realm == "production" {
		out.Channel = "store"
	} else if a.realm == "development" {
		out.Channel = "developer"
	}
	copy(out.Binding[:], fingerprint)
	out.SourceSHA512 = a.private
	out.Scope = clouddata.Scope{Environment: a.realm, Game: a.game, BuildSHA512: a.public, Version: a.version, AccountID: a.uid,
		Device: hex.EncodeToString(a.device), CanDatabase: a.kind == "database", CanFiles: a.kind == "files", Expires: a.expiry}
	return out, nil
}
