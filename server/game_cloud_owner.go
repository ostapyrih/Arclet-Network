package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

const gameCloudCollections = 8

var gameCloudCollectionQuota = errors.New("Game Cloud Data collection quota")

type gameCloudOwnerAction struct {
	Environment string `json:"environment"`
	Action      string `json:"action"`
	Name        string `json:"name,omitempty"`
}
type gameCloudOwnerView struct {
	Game            string          `json:"game"`
	Environment     string          `json:"environment"`
	Enabled         bool            `json:"enabled"`
	CollectionLimit int             `json:"collectionLimit"`
	Collections     json.RawMessage `json:"collections"`
}

func (cfg gameCloudConfig) ownerHTTP(w http.ResponseWriter, r *http.Request) {
	game := r.PathValue("game")
	// The environment field is a control-plane selection only. It never scopes
	// a game request, and the Console cannot issue player leases or read values.
	if !cfg.transport(r) || gameCloudHeader(r, "Origin") != "https://"+cfg.host ||
		!sameOriginAccountJSON(r) || !gameCloudPayload(r, 1024) ||
		len(r.Header.Values("Authorization")) != 0 || !cfg.projects[game] {
		gameCloudError(w, 403, "denied")
		return
	}
	cookie, e := r.Cookie(cookieName)
	if e != nil || !keyRE.MatchString(cookie.Value) {
		gameCloudError(w, 401, "sign_in")
		return
	}
	var in gameCloudOwnerAction
	if !gameCloudDecode(w, r, &in) || !(in.Environment == "development" || in.Environment == "testers" || in.Environment == "production") ||
		(in.Action == "create" && !cloudCollectionName.MatchString(in.Name)) || (in.Action != "create" && in.Name != "") {
		gameCloudError(w, 400, "invalid")
		return
	}
	switch in.Action {
	case "status", "create", "enable", "disable":
	default:
		gameCloudError(w, 400, "invalid")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	out := gameCloudOwnerView{Game: game, Environment: in.Environment, CollectionLimit: gameCloudCollections}
	tx, e := cfg.db.BeginTx(ctx, nil)
	if e != nil {
		cloudLaunchFailure(w, e)
		return
	}
	defer tx.Rollback()
	if e = gameCloudOwnerRun(ctx, tx, digest(cookie.Value), in, &out); e == nil {
		e = tx.Commit()
	}
	switch {
	case e == nil:
		gameCloudJSON(w, 200, out)
	case errors.Is(e, errConflict):
		gameCloudError(w, 409, "conflict")
	case errors.Is(e, gameCloudCollectionQuota):
		gameCloudError(w, 429, "quota_collections")
	default:
		cloudLaunchFailure(w, e)
	}
}
func gameCloudOwnerRun(ctx context.Context, tx *sql.Tx, session []byte, in gameCloudOwnerAction, out *gameCloudOwnerView) error {
	var owner int64
	if e := tx.QueryRowContext(ctx, `SELECT p.owner_id FROM public.developer_projects p
 JOIN public.sessions s ON s.account_id=p.owner_id WHERE p.game=$1 AND s.digest=$2
 AND s.device IS NULL AND s.slot IS NULL AND s.expires>statement_timestamp() FOR UPDATE OF p FOR SHARE OF s`,
		out.Game, session).Scan(&owner); e != nil {
		return e
	}
	if in.Action != "status" {
		if _, e := tx.ExecContext(ctx, `INSERT INTO arclet_game_cloud.game_access(environment,game)
 VALUES($1,$2) ON CONFLICT DO NOTHING`, in.Environment, out.Game); e != nil {
			return e
		}
	}
	switch in.Action {
	case "enable", "disable":
		res, e := tx.ExecContext(ctx, `UPDATE arclet_game_cloud.game_access SET enabled=$3,epoch=epoch+1
 WHERE environment=$1 AND game=$2 AND enabled<>$3`, in.Environment, out.Game, in.Action == "enable")
		if e != nil {
			return e
		}
		if n, e := res.RowsAffected(); e != nil || n != 1 {
			return errConflict
		}
	case "create":
		var n int
		if e := tx.QueryRowContext(ctx, `SELECT count(*) FROM arclet_game_cloud.cd_collections
 WHERE environment=$1 AND game=$2 AND kind='database'`, in.Environment, out.Game).Scan(&n); e != nil {
			return e
		}
		if n >= gameCloudCollections {
			return gameCloudCollectionQuota
		}
		res, e := tx.ExecContext(ctx, `INSERT INTO arclet_game_cloud.cd_collections
 (environment,game,name,kind,schema_version,owner_limit,byte_limit,item_limit)
 VALUES($1,$2,$3,'database',1,8,65536,64) ON CONFLICT DO NOTHING`, in.Environment, out.Game, in.Name)
		if e != nil {
			return e
		}
		if n, e := res.RowsAffected(); e != nil || n != 1 {
			return errConflict
		}
	}
	return tx.QueryRowContext(ctx, `SELECT coalesce((SELECT enabled FROM arclet_game_cloud.game_access WHERE environment=$1 AND game=$2),false),
 coalesce((SELECT json_agg(entries ORDER BY entries.name) FROM (
 SELECT c.name,c.schema_version AS schema,c.owner_limit AS "ownerLimit",c.byte_limit AS "byteLimit",c.item_limit AS "itemLimit",
 COALESCE(sum(o.bytes),0) AS bytes,count(o.key) AS items
 FROM arclet_game_cloud.cd_collections c LEFT JOIN arclet_game_cloud.cd_objects o USING(environment,game,name,kind)
 WHERE c.environment=$1 AND c.game=$2 AND c.kind='database' GROUP BY c.environment,c.game,c.name,c.kind
 ) entries),'[]')`, in.Environment, out.Game).Scan(&out.Enabled, &out.Collections)
}
