package main

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const checkpointBytes = 16384

var asleep = errors.New("empty session")

// arc_world is the existing WASM export for a Sessions checkpoint, not a world server.
func (v *vm) checkpointBuffer() ([]byte, error) {
	f := v.module.ExportedFunction("arc_world")
	if f == nil {
		return nil, invalidModule
	}
	ptr, _, err := execute(context.Background(), f)
	if err != nil || len(ptr) != 1 || ptr[0] > 262144 {
		return nil, invalidModule
	}
	buf, ok := v.module.Memory().Read(uint32(ptr[0]), checkpointBytes)
	if !ok {
		return nil, invalidModule
	}
	v.checkpointPtr = uint32(ptr[0])
	v.persistent = true
	return buf, nil
}

func (h *hub) restore(r *match) error {
	buf, err := r.machine.checkpointBuffer()
	if err != nil {
		return err
	}
	var state []byte
	c := r.config
	if err = h.db.QueryRow("SELECT state FROM session_saves WHERE game=$1 AND owner_id=$2 AND name=$3", r.room.Game, c.owner, c.save).Scan(&state); err != nil && err != sql.ErrNoRows {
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
	state, ok := r.machine.module.Memory().Read(r.machine.checkpointPtr, checkpointBytes)
	if !ok {
		return invalidModule
	}
	if string(state) == string(r.saved) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c := r.config
	if _, err := h.db.ExecContext(ctx, "INSERT INTO session_saves VALUES($1,$2,$3,$4) ON CONFLICT(game,owner_id,name) DO UPDATE SET state=excluded.state", r.room.Game, c.owner, c.save, state); err != nil {
		return err
	}
	h.usage.record(r.room.Game, 0, consumption{writes: 1})
	r.saved = append(r.saved[:0], state...)
	return nil
}

func (h *hub) refreshSession(ctx context.Context, r *match) error {
	for i, s := range r.players {
		if s == nil {
			continue
		}
		var valid bool
		if s.privateMatch {
			valid = h.privatePlay.active(s.hash, s.player, r.room.Game, r.room.Version, "", time.Now())
		} else if err := h.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM sessions WHERE digest=$1 AND account_id=$2 AND expires>now())", s.hash, s.player).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			if err := h.drop(r, i); err != nil {
				return err
			}
		}
	}
	if r.config.save == "" {
		return nil
	}
	return h.checkpoint(r)
}
