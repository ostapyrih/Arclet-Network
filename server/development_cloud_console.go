package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"regexp"
	"time"
)

// Private development control plane. No raw objects, player credentials,
// environment selector, arbitrary grants or ACL editor are exposed.
const cloudCollectionLimit = 8

var cloudCollectionName = regexp.MustCompile("^[A-Za-z0-9_-]{1,48}$")
var errCollectionLimit = errors.New("collection limit")
var errConsoleDisabled = errors.New("console unavailable")

type cloudConsoleAction struct {
	Game    string `json:"game"`
	Action  string `json:"action"`
	Name    string `json:"name,omitempty"`
	Version *int   `json:"version,omitempty"`
	Digest  string `json:"sha512,omitempty"`
}
type cloudConsoleBuild struct {
	Version int    `json:"version"`
	Digest  string `json:"sha512"`
	Enabled bool   `json:"enabled"`
}
type cloudConsoleView struct {
	Game            string              `json:"game"`
	Environment     string              `json:"environment"`
	Builds          []cloudConsoleBuild `json:"builds"`
	Collections     json.RawMessage     `json:"collections"`
	CollectionLimit int                 `json:"collectionLimit"`
}

func (in cloudConsoleAction) valid() bool {
	if !projectID.MatchString(in.Game) {
		return false
	}
	switch in.Action {
	case "status":
		return in.Name == "" && in.Digest == "" && in.Version == nil
	case "create":
		return cloudCollectionName.MatchString(in.Name) && in.Version == nil && in.Digest == ""
	case "enable", "disable":
		return in.Name == "" && in.Version != nil && *in.Version >= 0 && *in.Version <= 0xffffff && buildHash.MatchString(in.Digest)
	}
	return false
}

func developmentCloudConsole(db *sql.DB, budget *limiter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Type", "application/json")
		fail := func(status int, code string) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
		}
		if os.Getenv("ARCLET_ENV") != "development" || os.Getenv("ARCLET_DEV_RUNTIME_AUTHORITY") != "bridge" ||
			!flagEnabled(devCloudFlag) || !flagEnabled("ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES") {
			fail(404, "unavailable")
			return
		}
		if r.Method != "POST" || r.Header.Get("Origin") != "https://"+r.Host || !sameOriginAccountJSON(r) || len(r.Header.Values("Authorization")) != 0 || r.URL.RawQuery != "" {
			fail(403, "denied")
			return
		}
		cookie, e := r.Cookie(cookieName)
		if e != nil || !keyRE.MatchString(cookie.Value) {
			fail(401, "sign_in")
			return
		}
		if !budget.allow("session:"+cookie.Value, 120) {
			fail(429, "busy")
			return
		}
		var in cloudConsoleAction
		if !accountRequestJSON(w, r, &in) || !in.valid() {
			fail(400, "invalid")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		out, err := cloudConsoleRun(ctx, db, in, digest(cookie.Value))
		switch {
		case err == nil:
			_ = json.NewEncoder(w).Encode(out)
		case errors.Is(err, errConsoleDisabled):
			fail(404, "unavailable")
		case errors.Is(err, errDenied), errors.Is(err, sql.ErrNoRows):
			fail(403, "denied")
		case errors.Is(err, errCollectionLimit):
			fail(429, "quota_collections")
		case errors.Is(err, errConflict):
			fail(409, "conflict")
		default:
			fail(503, "unavailable")
		}
	}
}

func cloudConsoleRun(ctx context.Context, db *sql.DB, in cloudConsoleAction, session []byte) (cloudConsoleView, error) {
	out := cloudConsoleView{Environment: "development", Game: in.Game, Builds: []cloudConsoleBuild{}, CollectionLimit: cloudCollectionLimit}
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	var ready bool
	if e = tx.QueryRowContext(ctx, `SELECT current_database()='arclet_development'
 AND to_regclass('public.development_bridge_projects') IS NOT NULL
 AND to_regclass('arclet_cloud_data.dev_access') IS NOT NULL
 AND to_regclass('arclet_cloud_data.cd_collections') IS NOT NULL
 AND to_regclass('arclet_cloud_data.cd_objects') IS NOT NULL`).Scan(&ready); e != nil {
		return out, e
	}
	if !ready {
		return out, errConsoleDisabled
	}
	// Acquire locks in the same order as the metadata projector. A project
	// must have opted in to the bridge independently of its Database grant.
	var enabled bool
	if e = tx.QueryRowContext(ctx, "SELECT enabled FROM development_bridge_projects WHERE game=$1 FOR SHARE", in.Game).Scan(&enabled); e != nil || !enabled {
		return out, errDenied
	}
	// Serialize concurrent edits against the project quota.
	var owner int64
	if e = tx.QueryRowContext(ctx, `SELECT p.owner_id FROM developer_projects p JOIN sessions s ON s.account_id=p.owner_id
 WHERE p.game=$1 AND s.digest=$2 AND s.device IS NULL AND s.slot IS NULL AND s.expires>statement_timestamp()
 FOR UPDATE OF p FOR SHARE OF s`, in.Game, session).Scan(&owner); e != nil {
		return out, e
	}
	switch in.Action {
	case "create":
		var count int
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM arclet_cloud_data.cd_collections WHERE environment='development' AND game=$1 AND kind='database'`, in.Game).Scan(&count); e != nil {
			return out, e
		}
		if count >= cloudCollectionLimit {
			return out, errCollectionLimit
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO arclet_cloud_data.cd_collections(environment,game,name,kind,schema_version,owner_limit,byte_limit,item_limit)
 VALUES ('development',$1,$2,'database',1,8,65536,64) ON CONFLICT DO NOTHING`, in.Game, in.Name)
		if err != nil {
			return out, err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return out, errConflict
		}
	case "enable", "disable":
		var res sql.Result
		if in.Action == "enable" {
			// Only an eligible exact server-registered build may opt in. This is
			// explicit project policy, not capability inference from a manifest.
			var ok bool
			if e = tx.QueryRowContext(ctx, `SELECT true FROM development_modules d
 JOIN developer_builds b ON b.project=d.game AND b.version=d.version AND b.sha512=d.sha512
 JOIN session_policy s ON s.game=d.game AND s.version=d.version
 WHERE d.game=$1 AND d.version=$2 AND d.sha512=$3 AND (b.policy & 2)=2 AND s.relay
 AND (`+testPermitLive+`) FOR SHARE OF d,b,s`, in.Game, *in.Version, in.Digest).Scan(&ok); e != nil || !ok {
				return out, errConflict
			}
			pin, err := hex.DecodeString(os.Getenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY"))
			if err != nil {
				return out, errDenied
			}
			if _, err = bridgeRegistrationScope(pin)(ctx, tx, owner, request{Game: in.Game, Version: in.Version, ServiceBuild: in.Digest}); err != nil {
				return out, errDenied
			}
			res, e = tx.ExecContext(ctx, `INSERT INTO arclet_cloud_data.dev_access AS a(game,version,sha512,can_database)
 VALUES($1,$2,$3,true) ON CONFLICT(game,version,sha512) DO UPDATE SET can_database=true WHERE NOT a.can_database`, in.Game, *in.Version, in.Digest)
		} else {
			res, e = tx.ExecContext(ctx, `UPDATE arclet_cloud_data.dev_access SET can_database=false WHERE game=$1 AND version=$2 AND sha512=$3 AND can_database`, in.Game, *in.Version, in.Digest)
		}
		if e != nil {
			return out, e
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return out, errConflict
		}
	}
	if e = tx.QueryRowContext(ctx, `SELECT coalesce(json_agg(entries ORDER BY entries.name),'[]') FROM (
 SELECT c.name,c.schema_version AS schema,c.owner_limit AS "ownerLimit",c.byte_limit AS "byteLimit",c.item_limit AS "itemLimit",
 COALESCE(sum(o.bytes),0) AS bytes,count(o.key) AS items
 FROM arclet_cloud_data.cd_collections c LEFT JOIN arclet_cloud_data.cd_objects o USING(environment,game,name,kind)
 WHERE c.environment='development' AND c.game=$1 AND c.kind='database' GROUP BY c.environment,c.game,c.name,c.kind
 ) entries`, in.Game).Scan(&out.Collections); e != nil {
		return out, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT d.version,d.sha512,coalesce(a.can_database,false),b.test_permit,b.test_signed_at,b.test_expires_at
 FROM development_modules d
 JOIN developer_builds b ON b.project=d.game AND b.version=d.version AND b.sha512=d.sha512
 JOIN session_policy s ON s.game=d.game AND s.version=d.version
 LEFT JOIN arclet_cloud_data.dev_access a ON a.game=d.game AND a.version=d.version AND a.sha512=d.sha512
 WHERE d.game=$1 AND (b.policy & 2)=2 AND s.relay AND (`+testPermitLive+`)
 ORDER BY d.version DESC LIMIT 16`, in.Game)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	pin, _ := hex.DecodeString(os.Getenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY"))
	for rows.Next() {
		var build cloudConsoleBuild
		var permit []byte
		var start, end time.Time
		if e = rows.Scan(&build.Version, &build.Digest, &build.Enabled, &permit, &start, &end); e != nil {
			return out, e
		}
		if _, err := verifyScopedPermit(pin, in.Game, build.Digest, permit, start, end); err == nil {
			out.Builds = append(out.Builds, build)
		}
	}
	if e = rows.Err(); e != nil {
		return out, e
	}
	return out, tx.Commit()
}
