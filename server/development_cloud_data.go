package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

const devCloudFlag = "ARCLET_ENABLE_DEVELOPMENT_CLOUD_DATA"
const devFilesFlag = "ARCLET_ENABLE_DEVELOPMENT_CLOUD_FILES"

func devCloudEnabled() bool { return os.Getenv(devCloudFlag) == "1" || os.Getenv(devFilesFlag) == "1" }

// Call only during startup of a dedicated Development TLS mux. A disabled
// feature is absent; an enabled but misconfigured service fails startup.
// Never attach to the player-facing or Production mux.
func mountDevelopmentCloudData(ctx context.Context, mux *http.ServeMux, c devCredentialConfig, inspect clouddata.Inspect) error {
	if !devCloudEnabled() {
		return nil
	}
	if mux == nil {
		return errDenied
	}
	h, err := developmentCloudHandler(ctx, c, inspect)
	if err != nil {
		return err
	}
	if os.Getenv(devCloudFlag) == "1" {
		mux.Handle("/api/v1/cloud-data/database/", h)
	}
	if os.Getenv(devFilesFlag) == "1" {
		mux.Handle("/api/v1/cloud-data/files/", h)
	}
	return nil
}

// No account-cookie, legacy or Store fallback.
func developmentCloudHandler(ctx context.Context, c devCredentialConfig, inspect clouddata.Inspect) (http.Handler, error) {
	dst := parseDevOrigin(c.Audience)
	if c.Audience == arcletProductionOrigin || !developmentTrustReady(c) || !devCloudEnabled() || (os.Getenv(devFilesFlag) == "1" && inspect == nil) {
		return nil, errDenied
	}
	switch a := c.Authority.(type) {
	case devSQLAuthority:
		if a.DB != c.DB || !c.singleDevOrigin || c.Issuer != c.Audience || c.scope != nil {
			return nil, errDenied
		}
	case devBridgeAuthority:
		pin, e := hex.DecodeString(os.Getenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY"))
		if e != nil || !equal(a.autoMetadata, pin) {
			return nil, errDenied
		}
		if a.db != c.DB || c.singleDevOrigin || c.Issuer == c.Audience || c.scope == nil ||
			a.client == nil || parseDevOrigin(a.issuer).url == "" || a.issuer == c.Issuer || a.issuer == c.Audience {
			return nil, errDenied
		}
		transport, ok := a.client.Transport.(*http.Transport)
		if !ok || transport == nil || transport.TLSClientConfig == nil || transport.TLSClientConfig.InsecureSkipVerify ||
			transport.TLSClientConfig.RootCAs == nil || len(transport.TLSClientConfig.Certificates) == 0 {
			return nil, errDenied
		}
		var mapped bool
		if err := c.DB.QueryRowContext(ctx, "SELECT to_regclass('public.development_bridge_subjects') IS NOT NULL AND to_regclass('public.development_bridge_projects') IS NOT NULL").Scan(&mapped); err != nil || !mapped {
			return nil, errDenied
		}
	default:
		return nil, errDenied
	}
	var isolated bool
	if err := c.DB.QueryRowContext(ctx, `SELECT current_database()='arclet_development'
 AND to_regclass('public.development_service_credentials') IS NOT NULL
 AND to_regclass('public.development_service_bindings') IS NOT NULL
 AND to_regclass('arclet_cloud_data.dev_access') IS NOT NULL
 AND to_regclass('arclet_cloud_data.cd_collections') IS NOT NULL
 AND to_regclass('arclet_cloud_data.cd_objects') IS NOT NULL
 AND to_regclass('arclet_cloud_data.cd_local_blocks') IS NOT NULL`).Scan(&isolated); err != nil || !isolated {
		return nil, errDenied
	}
	blobs, err := cloudFilesStorage("development")
	if err != nil {
		return nil, err
	}
	h, err := clouddata.NewLocalAPI(c.DB, "development", c.verifyDevCloudLaunch, inspect, blobs)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.Host != dst.host || len(r.Header.Values("Cookie")) != 0 || len(r.Header.Values("Origin")) != 0 ||
			r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			devDeny(w, errDenied)
			return
		}
		h.ServeHTTP(w, r)
	}), nil
}

// Recheck the signed delegation recorded at exchange, the live pairing, AT28,
// registration, tester/owner status and trusted per-build opt-in. The secret
// never becomes a project selector or a database credential.
func (c devCredentialConfig) verifyDevCloudLaunch(ctx context.Context, tx *sql.Tx, bearer string) (clouddata.Launch, error) {
	var denied clouddata.Launch
	token, ok := strings.CutPrefix(bearer, devCredentialPrefix)
	if !ok || !keyRE.MatchString(token) || !devCloudEnabled() || !developmentTrustReady(c) {
		return denied, errDenied
	}
	lock := false
	fresh := tx == nil
	if fresh {
		var err error
		tx, err = c.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
		if err != nil {
			return denied, err
		}
		defer tx.Rollback()
	} else if err := tx.QueryRowContext(ctx, "SELECT NOT current_setting('transaction_read_only')::boolean").Scan(&lock); err != nil {
		return denied, err
	}
	suffix := ""
	if lock {
		suffix = " FOR SHARE"
	}
	var raw string
	var localUID int64
	var expiry time.Time
	err := tx.QueryRowContext(ctx, `SELECT claims->>'delegation',(claims->>'account')::bigint,valid_until
 FROM development_service_credentials WHERE credential_digest=$1 AND valid_until>statement_timestamp()`+suffix, digest(token)).Scan(&raw, &localUID, &expiry)
	if err != nil {
		return denied, err
	}
	g, err := c.claims(raw, time.Now().UTC(), false)
	if err != nil {
		return denied, errDenied
	}
	in := request{Game: g.Game, Version: g.Version, ServiceBuild: g.Hash, Device: g.Device, Slot: *g.Slot}
	var uid int64
	var permitEnd time.Time
	pairedUntil := expiry
	bridge, bridged := c.Authority.(devBridgeAuthority)
	if bridged {
		if g.ProofAlg != devProofP256 || g.LaunchID < 1 || g.BridgeRef == "" {
			return denied, errDenied
		}
		err = tx.QueryRowContext(ctx, `SELECT s.actor_id FROM development_bridge_subjects s
 JOIN development_bridge_projects p ON p.game=$2 AND p.enabled WHERE s.profile_alias=$1`+suffix, g.Profile, g.Game).Scan(&uid)
		if err != nil || uid < 1 || uid != localUID {
			return denied, errDenied
		}
		if lock {
			// Registration and AT28 must remain stable through the local commit.
			var present bool
			err = tx.QueryRowContext(ctx, `SELECT true FROM development_modules d
 JOIN developer_builds b ON b.project=d.game AND b.sha512=d.sha512 AND b.version=d.version
 JOIN session_policy s ON s.game=d.game AND s.version=d.version
 WHERE d.game=$1 AND d.version=$2 AND d.sha512=$3 FOR SHARE OF d,b,s`, g.Game, *g.Version, g.Hash).Scan(&present)
			if err != nil || !present {
				return denied, errDenied
			}
		}
		pub, e := hex.DecodeString(os.Getenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY"))
		if e != nil || !equal(pub, bridge.autoMetadata) {
			return denied, errDenied
		}
		permitEnd, err = bridgeRegistrationScope(pub)(ctx, tx, uid, in)
	} else {
		if _, ok := c.Authority.(devSQLAuthority); !ok || g.BridgeRef != "" || g.LaunchID != 0 {
			return denied, errDenied
		}
		uid, pairedUntil, err = devCurrentSQL(ctx, tx, g, lock)
		if err != nil || uid < 1 || uid != localUID {
			return denied, errDenied
		}
		permitEnd, err = developmentScopeCheck(ctx, tx, uid, in, lock)
	}
	if err != nil {
		return denied, err
	}
	var database, files bool
	err = tx.QueryRowContext(ctx, `SELECT can_database,can_files FROM arclet_cloud_data.dev_access
 WHERE game=$1 AND version=$2 AND sha512=$3`+suffix, g.Game, *g.Version, g.Hash).Scan(&database, &files)
	database = database && os.Getenv(devCloudFlag) == "1"
	files = files && os.Getenv(devFilesFlag) == "1"
	if err != nil || (!database && !files) {
		return denied, errDenied
	}
	if bridged && fresh {
		// No outbound I/O in a database transaction. An unavailable source is not
		// an implicit grant. Local checks inside the write transaction are separate
		// from the latest remote decision, never a distributed locking promise.
		if err := tx.Rollback(); err != nil {
			return denied, errDenied
		}
		current, e := bridge.Current(ctx, g)
		if e != nil || current != uid {
			return denied, errDenied
		}
	}
	end := minTime(expiry, pairedUntil, permitEnd, c.Keys[g.KeyID].NotAfter).UTC()
	if !time.Now().Before(end) {
		return denied, errDenied
	}
	return clouddata.Launch{Binding: sha256.Sum256([]byte(raw)), Channel: "test", Scope: clouddata.Scope{
		Environment: "development", Game: g.Game, Version: *g.Version, BuildSHA512: g.Hash,
		Device: g.Device, AccountID: uid, Expires: end, CanDatabase: database, CanFiles: files,
	}}, nil
}
