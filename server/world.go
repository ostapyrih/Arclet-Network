package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const worldBytes = 16384

var asleep = errors.New("empty world")

// Policy is imported exclusively from the signed publisher catalog.
type worldPolicy struct {
	Capacity int  `json:"max_players"`
	Create   bool `json:"player_servers"`
}

func registerModule(db *sql.DB, g catalogGame, v int, code []byte, rpc bool) error {
	policy := worldPolicy{}
	if g.World != nil {
		policy = *g.World
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec("INSERT INTO match_modules(game,version,wasm,capacity,player_servers) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING", g.ID, v, code, policy.Capacity, policy.Create)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 && g.World != nil {
		if _, err = tx.Exec("INSERT INTO worlds(game,version,title) VALUES($1,$2,'Official')", g.ID, v); err != nil {
			return err
		}
	}
	if g.Sessions != nil {
		if err := installPolicy(tx, g, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func worldAction(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if in.Version == nil || !awardGame.MatchString(in.Game) || in.Cursor < 0 {
		return errConflict
	}
	var limit int
	var allow bool
	if err := tx.QueryRowContext(ctx, "SELECT capacity,player_servers FROM match_modules WHERE game=$1 AND version=$2 AND capacity>0", in.Game, *in.Version).Scan(&limit, &allow); err != nil {
		return errConflict
	}
	out.CanCreate = allow
	out.Capacity = limit
	switch in.Action {
	case "worldCreate":
		name := strings.TrimSpace(in.Text)
		if !allow || name == "" || len(name) > 32 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return errConflict
		}
		return tx.QueryRowContext(ctx, "INSERT INTO worlds(game,version,creator,title) VALUES($1,$2,$3,$4) RETURNING id", in.Game, *in.Version, uid, name).Scan(&out.Next)
	case "worldList":
		if allow {
			if err := tx.QueryRowContext(ctx, "SELECT NOT EXISTS(SELECT FROM worlds WHERE game=$1 AND version=$2 AND creator=$3)", in.Game, *in.Version, uid).Scan(&out.CanCreate); err != nil {
				return err
			}
		}
		rows, err := tx.QueryContext(ctx, `SELECT w.id,w.title,coalesce(a.nick,''),coalesce(w.creator=$4,false)
  FROM worlds w LEFT JOIN accounts a ON a.id=w.creator WHERE game=$1 AND version=$2 AND w.id>$3 ORDER BY w.id LIMIT 9`, in.Game, *in.Version, in.Cursor, uid)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item socialItem
			var mine bool
			if err = rows.Scan(&item.ID, &item.Text, &item.Nick, &mine); err != nil {
				return err
			}
			if len(out.Items) == 8 {
				out.Next = out.Items[7].ID
				break
			}
			if mine {
				item.State = "mine"
			}
			out.Items = append(out.Items, item)
		}
		return rows.Err()
	case "worldJoin":
		if in.Device == "" {
			return errDenied
		}
		id, err := strconv.ParseInt(in.Code, 10, 64)
		if err != nil || id < 1 {
			return errConflict
		}
		if err = tx.QueryRowContext(ctx, "SELECT id FROM worlds WHERE id=$1 AND game=$2 AND version=$3", id, in.Game, *in.Version).Scan(&out.world); err != nil {
			return errConflict
		}
		out.player = uid
		out.session = digest(in.Token)
		out.Ticket = secret(32)
		out.Lobby = &lobbyView{Code: fmt.Sprintf("world-%d", id), Game: in.Game, Version: *in.Version, Started: true, Public: true}
		return nil
	}
	return errConflict
}

func (v *vm) worldBuffer() ([]byte, error) {
	f := v.module.ExportedFunction("arc_world")
	if f == nil {
		return nil, invalidModule
	}
	ptr, _, err := execute(context.Background(), f)
	if err != nil || len(ptr) != 1 || ptr[0] > 262144 {
		return nil, invalidModule
	}
	buf, ok := v.module.Memory().Read(uint32(ptr[0]), worldBytes)
	if !ok {
		return nil, invalidModule
	}
	v.worldPtr = uint32(ptr[0])
	v.persistent = true
	return buf, nil
}

func (h *hub) restore(r *match) error {
	buf, err := r.machine.worldBuffer()
	if err != nil {
		return err
	}
	var state []byte
	if c := r.config; c != nil {
		err = h.db.QueryRow("SELECT state FROM session_saves WHERE game=$1 AND owner_id=$2 AND name=$3", r.room.Game, c.owner, c.save).Scan(&state)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
	} else if err = h.db.QueryRow("SELECT state FROM worlds WHERE id=$1", r.world).Scan(&state); err != nil {
		return err
	}
	h.usage.record(r.room.Game, 0, consumption{reads: 1})
	if state != nil {
		r.saved = state
		copy(buf, state)
	}
	return nil
}

func (h *hub) checkpoint(r *match) error {
	state, ok := r.machine.module.Memory().Read(r.machine.worldPtr, worldBytes)
	if !ok {
		return invalidModule
	}
	if string(state) == string(r.saved) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if c := r.config; c != nil {
		if _, err := h.db.ExecContext(ctx, "INSERT INTO session_saves VALUES($1,$2,$3,$4) ON CONFLICT(game,owner_id,name) DO UPDATE SET state=excluded.state", r.room.Game, c.owner, c.save, state); err != nil {
			return err
		}
	} else if _, err := h.db.ExecContext(ctx, "UPDATE worlds SET state=$2 WHERE id=$1", r.world, state); err != nil {
		return err
	}
	h.usage.record(r.room.Game, 0, consumption{writes: 1})
	r.saved = append(r.saved[:0], state...)
	return nil
}

func (h *hub) refreshWorld(ctx context.Context, r *match) error {
	for i, s := range r.players {
		if s == nil {
			continue
		}
		var valid bool
		if err := h.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM sessions WHERE digest=$1 AND account_id=$2 AND expires>now())", s.hash, s.player).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			if err := h.drop(r, i); err != nil {
				return err
			}
		}
	}
	if r.config != nil && r.config.save == "" {
		return nil
	}
	return h.checkpoint(r)
}

func (h *hub) occupancy(out *result) {
	for i, item := range out.Items {
		h.mu.RLock()
		r := h.rooms[fmt.Sprintf("world-%d", item.ID)]
		h.mu.RUnlock()
		if r != nil {
			r.mu.Lock()
			for _, s := range r.players {
				if s != nil && s.addr != nil {
					out.Items[i].Online++
				}
			}
			r.mu.Unlock()
		}
	}
}
