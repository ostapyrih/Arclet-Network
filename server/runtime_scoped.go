package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// All query strings passed here are constants owned by this package.
// Scoped registries use the same physical worker and global positive ID sequence.
func runtimeSQL(scoped bool, q string) string {
	if scoped {
		return strings.NewReplacer("runtime_instances", "scoped_runtime_instances", "runtime_templates", "scoped_runtime_templates", "runtime_instance_events", "scoped_runtime_instance_events").Replace(q)
	}
	return q
}
func readScopedSpec(ctx context.Context, db *sql.DB, k serviceBuildKey, name string) (instanceSpec, error) {
	p := instanceSpec{Game: k.Game, Environment: k.Environment, BuildSHA512: k.SHA512, Template: name}
	e := db.QueryRowContext(ctx, `SELECT version,seats,limit_instances,allow_players,autostart,always_on,idle_seconds FROM scoped_runtime_templates WHERE game=$1 AND environment=$2 AND build_sha512=$3 AND name=$4`, k.Game, k.Environment, k.SHA512, name).Scan(&p.Version, &p.Seats, &p.Limit, &p.AllowPlayers, &p.Autostart, &p.AlwaysOn, &p.IdleSeconds)
	return p, e
}
func (h *hub) scopedInstanceRequest(ctx context.Context, l serviceLaunch, in request, out *result) error {
	k := l.Build
	if out.launch == nil || out.launch.Build != k || !k.valid() || in.Game != k.Game || in.Version == nil || *in.Version != k.Version || !instanceAction(in.Action) || !validInstanceTemplate(in.Text) || !validInstanceKey(in.Detail) {
		return errDenied
	}
	h.creation.Lock()
	defer h.creation.Unlock()
	if !h.runtimeHealthy.Load() {
		return errInstanceUnavailable
	}
	tx, e := h.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = h.servicePlay.verify(ctx, tx, out.session, out.player, k, time.Now()); e != nil {
		return e
	}
	var owner bool
	if e = tx.QueryRowContext(ctx, `SELECT owner_id=$2 FROM developer_projects WHERE game=$1`, k.Game, out.player).Scan(&owner); e != nil {
		return e
	}
	p, e := readScopedSpec(ctx, h.db, k, in.Text)
	if e == sql.ErrNoRows {
		return errInstanceDenied
	}
	if e != nil {
		return e
	}
	if p.Version != k.Version || !owner && !p.AllowPlayers {
		return errInstanceDenied
	}
	if in.Action == "instanceTransfer" {
		if e = h.approveInstanceSwitch(in, out); e != nil {
			return e
		}
	}
	id, e := h.requestScopedInstance(ctx, p, in.Detail, false)
	if e != nil {
		return e
	}
	r, e := h.ensureRuntimeInstance(ctx, id, true)
	if e != nil {
		return e
	}
	// Keep the proof's DB row locks through reservation; no response escapes on failed commit.
	if _, e = h.servicePlay.verify(ctx, tx, out.session, out.player, k, time.Now()); e != nil {
		return e
	}
	if e = h.admitInstance(in, out, id, r); e != nil {
		return e
	}
	return tx.Commit()
}
func (h *hub) requestScopedInstance(ctx context.Context, p instanceSpec, key string, admin bool) (int64, error) {
	tx, e := h.db.BeginTx(ctx, nil)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	var id int64
	var desired string
	e = tx.QueryRowContext(ctx, `SELECT id,desired FROM scoped_runtime_instances WHERE game=$1 AND template=$2 AND instance_key=$3 AND environment=$4 AND build_sha512=$5 FOR UPDATE`, p.Game, p.Template, key, p.Environment, p.BuildSHA512).Scan(&id, &desired)
	if e == nil {
		if desired == "stopped" && !admin {
			return id, errInstanceStopped
		}
		if desired != "running" {
			var count int
			if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM scoped_runtime_instances WHERE game=$1 AND template=$2 AND environment=$3 AND build_sha512=$4 AND desired='running'`, p.Game, p.Template, p.Environment, p.BuildSHA512).Scan(&count); e != nil {
				return id, e
			}
			if count >= p.Limit {
				return id, errInstanceQuota
			}
		}
		if _, e = tx.ExecContext(ctx, `UPDATE scoped_runtime_instances SET desired='running',
    retry_at=CASE WHEN $2 THEN now() ELSE retry_at END WHERE id=$1`, id, admin); e != nil {
			return id, e
		}
		return id, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return id, e
	}
	// Hard cap on registry keys, not just live interpreters. Stale sleeping
	// keys can be retired explicitly by the owner after verifying no players.
	var count int
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM scoped_runtime_instances WHERE game=$1`, p.Game).Scan(&count); e != nil {
		return id, e
	}
	if count >= 128 {
		return id, errInstanceQuota
	}
	if !admin && !p.Autostart {
		return id, errInstanceDenied
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM scoped_runtime_instances WHERE game=$1 AND template=$2 AND environment=$3 AND build_sha512=$4 AND desired='running'`, p.Game, p.Template, p.Environment, p.BuildSHA512).Scan(&count); e != nil {
		return id, e
	}
	if count >= p.Limit {
		return id, errInstanceQuota
	}
	if e = tx.QueryRowContext(ctx, `INSERT INTO scoped_runtime_instances(game,template,version,instance_key,desired,environment,build_sha512)
 VALUES($1,$2,$3,$4,'running',$5,$6) RETURNING id`, p.Game, p.Template, p.Version, key, p.Environment, p.BuildSHA512).Scan(&id); e != nil {
		return id, e
	}
	if e = recordInstance(ctx, tx, id, "created", true); e != nil {
		return id, e
	}
	return id, tx.Commit()
}

func (h *hub) scopeLiveRecord(rec *instanceRecord, k serviceBuildKey) {
	rec.State = rec.Desired
	if rec.Desired == "running" {
		rec.State = "starting"
		if rec.Event == "start-failed" || rec.Event == "exited" {
			rec.State = "retrying"
		}
		if !h.runtimeHealthy.Load() {
			rec.State = "unavailable"
		}
		if r := h.instanceRoom(rec.ID); r != nil && r.serviceBuild == k {
			r.mu.Lock()
			if !r.closed {
				rec.State = "ready"
				rec.CPUMillis = r.machine.spent.Milliseconds()
				for _, s := range r.players {
					if s != nil && s.addr != nil {
						rec.Players++
					}
				}
			}
			r.mu.Unlock()
		}
	}
}
func (h *hub) scopedRuntimeAdmin(ctx context.Context, game string, in instanceAdminInput) (map[string]any, error) {
	env := in.Environment
	k := serviceBuildKey{Game: game, Environment: env, SHA512: in.BuildSHA512}
	out := map[string]any{"ok": true}
	switch in.Action {
	case "list":
		var templates json.RawMessage
		if e := h.db.QueryRowContext(ctx, `SELECT coalesce(json_agg(t ORDER BY t.template,t.version DESC,t.build_sha512),'[]') FROM (SELECT name AS template,version,seats,limit_instances AS limit,allow_players AS "allowPlayers",autostart,always_on AS "alwaysOn",idle_seconds AS "idleSeconds",build_sha512,true AS manageable FROM scoped_runtime_templates WHERE game=$1 AND environment=$2) t`, game, env).Scan(&templates); e != nil {
			return nil, e
		}
		rows, e := h.db.QueryContext(ctx, `SELECT i.id,i.instance_key,i.template,i.version,i.desired,i.generation,t.seats,i.last_event,i.event_at,i.build_sha512 FROM scoped_runtime_instances i JOIN scoped_runtime_templates t ON (t.game,t.environment,t.build_sha512,t.name,t.version)=(i.game,i.environment,i.build_sha512,i.template,i.version) WHERE i.game=$1 AND i.environment=$2 ORDER BY i.event_at DESC,i.id LIMIT 128`, game, env)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		items := []instanceRecord{}
		for rows.Next() {
			var r instanceRecord
			if e = rows.Scan(&r.ID, &r.Key, &r.Template, &r.Version, &r.Desired, &r.Generation, &r.Seats, &r.Event, &r.At, &r.BuildSHA512); e != nil {
				return nil, e
			}
			k.SHA512, k.Version = r.BuildSHA512, r.Version
			h.scopeLiveRecord(&r, k)
			items = append(items, r)
		}
		return map[string]any{"workerReady": h.runtimeHealthy.Load(), "templates": templates, "instances": items}, rows.Err()
	case "events":
		var data json.RawMessage
		e := h.db.QueryRowContext(ctx, `SELECT (SELECT coalesce(json_agg(x ORDER BY x.id DESC),'[]') FROM (SELECT e.id,e.event,e.occurred_at AS at FROM scoped_runtime_instance_events e WHERE e.instance_id=i.id ORDER BY e.id DESC LIMIT 64)x) FROM scoped_runtime_instances i WHERE i.id=$1 AND i.game=$2 AND i.environment=$3`, in.ID, game, env).Scan(&data)
		return map[string]any{"events": data}, e
	case "configure":
		p := in.Spec
		if p == nil || !validInstanceTemplate(p.Template) || p.Seats < 1 || p.Seats > 32 || p.Limit < 1 || p.Limit > projectInstanceLimit || p.IdleSeconds < 60 || p.IdleSeconds > 3600 {
			return nil, errConflict
		}
		k.SHA512, k.Version = p.BuildSHA512, p.Version
		if !k.valid() {
			return nil, errConflict
		}
		var n int
		if e := h.db.QueryRowContext(ctx, `SELECT count(*) FROM scoped_runtime_templates WHERE game=$1 AND environment=$2 AND build_sha512=$3 AND name<>$4`, game, env, k.SHA512, p.Template).Scan(&n); e != nil {
			return nil, e
		}
		if n >= 8 {
			return nil, errInstanceQuota
		}
		res, e := h.db.ExecContext(ctx, `INSERT INTO scoped_runtime_templates(game,environment,build_sha512,name,version,seats,limit_instances,allow_players,autostart,always_on,idle_seconds)
 SELECT game,environment,build_sha512,$4,version,$6,$7,$8,$9,$10,$11 FROM service_builds WHERE game=$1 AND environment=$2 AND build_sha512=$3 AND version=$5 AND wasm IS NOT NULL AND capacity>=$6
 ON CONFLICT(game,environment,build_sha512,name) DO UPDATE SET seats=excluded.seats,limit_instances=excluded.limit_instances,allow_players=excluded.allow_players,autostart=excluded.autostart,always_on=excluded.always_on,idle_seconds=excluded.idle_seconds
 WHERE NOT EXISTS(SELECT FROM scoped_runtime_instances i WHERE (i.game,i.environment,i.build_sha512,i.template)=(excluded.game,excluded.environment,excluded.build_sha512,excluded.name) AND i.desired='running')`, game, env, k.SHA512, p.Template, p.Version, p.Seats, p.Limit, p.AllowPlayers, p.Autostart, p.AlwaysOn, p.IdleSeconds)
		if e != nil {
			return nil, e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, errConflict
		}
	case "start":
		if !k.valid() || !validInstanceTemplate(in.Template) || !validInstanceKey(in.Key) {
			return nil, errConflict
		}
		p, e := readScopedSpec(ctx, h.db, k, in.Template)
		if e != nil {
			return nil, e
		}
		id, e := h.requestScopedInstance(ctx, p, in.Key, true)
		if e != nil {
			return nil, e
		}
		out["id"] = id
		_, e = h.ensureRuntimeInstance(ctx, id, true)
		if e != nil {
			out["state"] = "pending"
		} else {
			out["state"] = "ready"
		}
	case "stop", "restart", "retire":
		var desired string
		if e := h.db.QueryRowContext(ctx, `SELECT desired FROM scoped_runtime_instances WHERE id=$1 AND game=$2 AND environment=$3`, in.ID, game, env).Scan(&desired); e != nil {
			return nil, e
		}
		if in.Action == "retire" {
			if desired == "running" || h.instanceRoom(in.ID) != nil {
				return nil, errConflict
			}
			_, e := h.db.ExecContext(ctx, `DELETE FROM scoped_runtime_instances WHERE id=$1 AND game=$2 AND environment=$3`, in.ID, game, env)
			return out, e
		}
		if _, e := h.db.ExecContext(ctx, `UPDATE scoped_runtime_instances SET desired='stopped' WHERE id=$1 AND game=$2 AND environment=$3`, in.ID, game, env); e != nil {
			return nil, e
		}
		if r := h.instanceRoom(in.ID); r != nil {
			select {
			case r.instance.stop <- struct{}{}:
			default:
			}
			select {
			case <-r.instance.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if in.Action == "restart" {
			if _, e := h.db.ExecContext(ctx, `UPDATE scoped_runtime_instances SET desired='running',retry_at=now() WHERE id=$1 AND game=$2 AND environment=$3`, in.ID, game, env); e != nil {
				return nil, e
			}
			_, e := h.ensureRuntimeInstance(ctx, in.ID, true)
			if e != nil {
				out["state"] = "pending"
			} else {
				out["state"] = "ready"
			}
		} else if e := recordInstance(ctx, h.db, in.ID, "stopped", true); e != nil {
			return nil, e
		}
	default:
		return nil, errConflict
	}
	return out, nil
}
