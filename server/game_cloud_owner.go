package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

func gameCloudCollectionLimit(kind string) int {
	if kind == "database" {
		return 32
	}
	return 8
}

var gameCloudCollectionQuota = errors.New("Game Cloud Data collection quota")
var gameCloudRulesInvalid = errors.New("invalid or oversized Cloud Data rules")

type gameCloudOwnerAction struct {
	Kind          string          `json:"kind,omitempty"`
	Environment   string          `json:"environment"`
	Action        string          `json:"action"`
	Name          string          `json:"name,omitempty"`
	Rules         json.RawMessage `json:"rules,omitempty"`
	Shared        *bool           `json:"shared,omitempty"`
	RulesRevision *int64          `json:"rulesRevision,omitempty"`
	cli           bool
}
type gameCloudOwnerView struct {
	Kind            string          `json:"kind,omitempty"`
	Game            string          `json:"game"`
	Environment     string          `json:"environment"`
	Enabled         bool            `json:"enabled"`
	CollectionLimit int             `json:"collectionLimit"`
	FilesAvailable  bool            `json:"filesAvailable,omitempty"`
	Collections     json.RawMessage `json:"collections"`
}

func (cfg gameCloudConfig) ownerHTTP(w http.ResponseWriter, r *http.Request) {
	game := r.PathValue("game")
	// The environment field is a control-plane selection only. It never scopes
	// a game request, and the Console cannot issue player leases or read values.
	if !cfg.transport(r) || !gameCloudPayload(r, 9216) || !projectID.MatchString(game) {
		gameCloudError(w, 403, "denied")
		return
	}
	token, cli := "", len(r.Header.Values("Authorization")) != 0
	if cli {
		if len(r.Header.Values("Authorization")) != 1 || r.Header.Get("Cookie") != "" ||
			gameCloudHeader(r, "Origin") != "" || r.Header.Get("Content-Type") != "application/json" {
			gameCloudError(w, 403, "denied")
			return
		}
		token = cliBearer(r)
	} else {
		if gameCloudHeader(r, "Origin") != "https://"+cfg.host || !sameOriginAccountJSON(r) {
			gameCloudError(w, 403, "denied")
			return
		}
		if cookie, e := r.Cookie(cookieName); e == nil && keyRE.MatchString(cookie.Value) {
			token = cookie.Value
		}
	}
	if token == "" {
		gameCloudError(w, 401, "sign_in")
		return
	}
	var in gameCloudOwnerAction
	if !gameCloudDecodeLimit(w, r, &in, 9216) || !(in.Environment == "development" || in.Environment == "testers" || in.Environment == "production") {
		gameCloudError(w, 400, "invalid")
		return
	}
	in.Kind = gameCloudKind(in.Kind)
	if in.Kind != "database" && (in.Kind != "files" || cfg.filesInspect == nil) {
		gameCloudError(w, 403, "denied")
		return
	}
	in.cli = cli
	valid := false
	switch in.Action {
	case "grant-player", "revoke-player":
		valid = in.Environment == "development" && in.Kind == "database" && nickRE.MatchString(in.Name) &&
			len(in.Rules) == 0 && in.Shared == nil && in.RulesRevision == nil
	case "status", "enable", "disable":
		valid = in.Name == "" && len(in.Rules) == 0 && in.Shared == nil && in.RulesRevision == nil
	case "create":
		valid = in.Kind == "database" && !cli && cloudCollectionName.MatchString(in.Name) && len(in.Rules) == 0 && in.Shared == nil && in.RulesRevision == nil
	case "validate-rules", "apply-rules":
		rules, err := clouddata.CompileRules(in.Rules)
		valid = err == nil && rules.Supports(clouddata.Kind(in.Kind)) && cloudCollectionName.MatchString(in.Name) && in.Shared != nil &&
			in.RulesRevision != nil && *in.RulesRevision >= 0
	}
	if !valid {
		gameCloudError(w, 400, "invalid")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	out := gameCloudOwnerView{Game: game, Environment: in.Environment, CollectionLimit: gameCloudCollectionLimit(in.Kind), FilesAvailable: cfg.filesInspect != nil}
	if in.Kind == "files" {
		out.Kind = in.Kind
	}
	tx, e := cfg.db.BeginTx(ctx, nil)
	if e != nil {
		cloudLaunchFailure(w, e)
		return
	}
	defer tx.Rollback()
	if e = gameCloudOwnerRun(ctx, tx, digest(token), in, &out); e == nil {
		e = tx.Commit()
	}
	switch {
	case e == nil:
		if in.Action == "grant-player" || in.Action == "revoke-player" {
			gameCloudJSON(w, 200, map[string]string{"game": game, "environment": in.Environment, "kind": in.Kind, "action": in.Action})
			return
		}
		gameCloudJSON(w, 200, out)
	case errors.Is(e, errConflict):
		gameCloudError(w, 409, "conflict")
	case errors.Is(e, gameCloudRulesInvalid):
		gameCloudError(w, 400, "invalid")
	case errors.Is(e, gameCloudCollectionQuota):
		gameCloudError(w, 429, "quota_collections")
	default:
		cloudLaunchFailure(w, e)
	}
}
func gameCloudOwnerRun(ctx context.Context, tx *sql.Tx, session []byte, in gameCloudOwnerAction, out *gameCloudOwnerView) error {
	kind := gameCloudKind(in.Kind)
	if kind != "database" && kind != "files" {
		return errDenied
	}
	var owner int64
	auth := `SELECT p.owner_id FROM public.developer_projects p
 JOIN public.sessions s ON s.account_id=p.owner_id WHERE p.game=$1 AND s.digest=$2
 AND s.device IS NULL AND s.slot IS NULL AND s.expires>statement_timestamp() FOR UPDATE OF p FOR SHARE OF s`
	if in.cli {
		auth = `SELECT p.owner_id FROM public.developer_projects p
 JOIN public.developer_cli_tokens s ON s.account_id=p.owner_id WHERE p.game=$1 AND s.digest=$2
 AND s.expires>statement_timestamp() FOR UPDATE OF p FOR SHARE OF s`
	}
	if e := tx.QueryRowContext(ctx, auth,
		out.Game, session).Scan(&owner); e != nil {
		return e
	}
	if in.Action == "grant-player" || in.Action == "revoke-player" {
		if in.Environment != "development" || kind != "database" || !nickRE.MatchString(in.Name) {
			return errDenied
		}
		var uid int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM public.accounts WHERE lower(nick)=lower($1) AND id<>$2 FOR SHARE`, in.Name, owner).Scan(&uid); err != nil {
			return err
		}
		if in.Action == "grant-player" {
			_, err := tx.ExecContext(ctx, `INSERT INTO public.developer_database_players(project,account_id,granted_by)
 VALUES($1,$2,$3) ON CONFLICT(project,account_id) DO UPDATE SET granted_by=excluded.granted_by`, out.Game, uid, owner)
			return err
		}
		// Invalidate existing credentials even if the player is re-added immediately.
		if _, err := tx.ExecContext(ctx, `DELETE FROM public.developer_database_players WHERE project=$1 AND account_id=$2`, out.Game, uid); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM arclet_game_cloud.game_leases l USING public.sessions s
 WHERE l.session=s.digest AND s.account_id=$1 AND l.game=$2 AND l.environment='development' AND l.kind='database'`, uid, out.Game)
		return err
	}
	if in.Action != "status" && in.Action != "validate-rules" {
		if _, e := tx.ExecContext(ctx, `INSERT INTO arclet_game_cloud.game_access(environment,game)
 VALUES($1,$2) ON CONFLICT DO NOTHING`, in.Environment, out.Game); e != nil {
			return e
		}
	}
	switch in.Action {
	case "enable", "disable":
		_, e := tx.ExecContext(ctx, `UPDATE arclet_game_cloud.game_access SET enabled=CASE WHEN $4='database' THEN $3 ELSE enabled END,
 epoch=epoch+CASE WHEN $4='database' THEN 1 ELSE 0 END,
 files_enabled=CASE WHEN $4='files' THEN $3 ELSE files_enabled END,
 files_epoch=files_epoch+CASE WHEN $4='files' THEN 1 ELSE 0 END
 WHERE environment=$1 AND game=$2 AND CASE WHEN $4='files' THEN files_enabled ELSE enabled END<>$3`, in.Environment, out.Game, in.Action == "enable", kind)
		if e != nil {
			return e
		}
		// Reapplying the same setting does not invalidate existing leases.
	case "validate-rules", "apply-rules":
		var bytes int
		if e := tx.QueryRowContext(ctx, "SELECT octet_length(($1::jsonb)::text)", string(in.Rules)).Scan(&bytes); e != nil || bytes > 8192 {
			return gameCloudRulesInvalid
		}
		// Resolve and lock the collection state before applying a compare-and-swap.
		// Never reinterpret existing private objects as shared (or the reverse).
		var currentRevision int64
		var shared bool
		e := tx.QueryRowContext(ctx, `SELECT shared,rules_revision FROM arclet_game_cloud.cd_collections
 WHERE environment=$1 AND game=$2 AND kind=$4 AND name=$3 FOR UPDATE`, in.Environment, out.Game, in.Name, kind).Scan(&shared, &currentRevision)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		exists := e == nil
		if in.RulesRevision == nil || *in.RulesRevision != currentRevision || in.Shared == nil {
			return errConflict
		}
		if exists && shared != *in.Shared {
			var hasObjects bool
			if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM arclet_game_cloud.cd_objects WHERE environment=$1 AND game=$2 AND kind=$4 AND name=$3)`, in.Environment, out.Game, in.Name, kind).Scan(&hasObjects); e != nil {
				return e
			}
			if hasObjects {
				return errConflict
			}
		}
		if !exists {
			var n int
			if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM arclet_game_cloud.cd_collections WHERE environment=$1 AND game=$2 AND kind=$3`, in.Environment, out.Game, kind).Scan(&n); e != nil {
				return e
			}
			if n >= gameCloudCollectionLimit(kind) {
				return gameCloudCollectionQuota
			}
		}
		if in.Action == "apply-rules" {
			if exists {
				_, e = tx.ExecContext(ctx, `UPDATE arclet_game_cloud.cd_collections
 SET shared=$4,access_rules=$5::jsonb,rules_revision=rules_revision+1
 WHERE environment=$1 AND game=$2 AND kind=$6 AND name=$3`, in.Environment, out.Game, in.Name, *in.Shared, string(in.Rules), kind)
			} else {
				ownerLimit, byteLimit, itemLimit := clouddata.GameDocumentsOwnerItems, clouddata.GameDocumentsCollectionBytes, clouddata.GameDocumentsCollectionItems
				if kind == "files" {
					ownerLimit, byteLimit, itemLimit = 8, clouddata.GameFilesCollectionBytes, 64
				}
				_, e = tx.ExecContext(ctx, `INSERT INTO arclet_game_cloud.cd_collections
 (environment,game,name,kind,schema_version,owner_limit,byte_limit,item_limit,shared,access_rules,rules_revision)
 VALUES($1,$2,$3,$6,1,$7,$8,$9,$4,$5::jsonb,1)`, in.Environment, out.Game, in.Name, *in.Shared, string(in.Rules), kind, ownerLimit, byteLimit, itemLimit)
			}
			if e != nil {
				return e
			}
		}
	case "create":
		if kind != "database" {
			return errDenied
		}
		var n int
		if e := tx.QueryRowContext(ctx, `SELECT count(*) FROM arclet_game_cloud.cd_collections
 WHERE environment=$1 AND game=$2 AND kind='database'`, in.Environment, out.Game).Scan(&n); e != nil {
			return e
		}
		if n >= gameCloudCollectionLimit(kind) {
			return gameCloudCollectionQuota
		}
		res, e := tx.ExecContext(ctx, `INSERT INTO arclet_game_cloud.cd_collections
 (environment,game,name,kind,schema_version,owner_limit,byte_limit,item_limit)
 VALUES($1,$2,$3,'database',1,$4,$5,$6) ON CONFLICT DO NOTHING`, in.Environment, out.Game, in.Name, clouddata.GameDocumentsOwnerItems, clouddata.GameDocumentsCollectionBytes, clouddata.GameDocumentsCollectionItems)
		if e != nil {
			return e
		}
		if n, e := res.RowsAffected(); e != nil || n != 1 {
			return errConflict
		}
	}
	return tx.QueryRowContext(ctx, `SELECT coalesce((SELECT CASE WHEN $3='files' THEN files_enabled ELSE enabled END FROM arclet_game_cloud.game_access WHERE environment=$1 AND game=$2),false),
 coalesce((SELECT json_agg(entries ORDER BY entries.name) FROM (
 SELECT c.name,c.schema_version AS schema,c.owner_limit AS "ownerLimit",c.byte_limit AS "byteLimit",c.item_limit AS "itemLimit",
 c.shared,c.rules_revision AS "rulesRevision",c.access_rules AS rules,c.access_rules::text AS "rulesSource",
 COALESCE(sum(o.bytes),0) AS bytes,count(o.key) AS items
 FROM arclet_game_cloud.cd_collections c LEFT JOIN arclet_game_cloud.cd_objects o USING(environment,game,name,kind)
 WHERE c.environment=$1 AND c.game=$2 AND c.kind=$3 GROUP BY c.environment,c.game,c.name,c.kind
 ) entries),'[]')`, in.Environment, out.Game, kind).Scan(&out.Enabled, &out.Collections)
}
