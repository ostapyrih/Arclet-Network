package main

import (
	"context"
	"log"

	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

// matchData resolves whose data this match may use: the realm and build that
// its module came from. Sessions of older consoles have no realm; their modules
// are installed only from the signed Store catalog, so a public one is Production.
func (h *hub) matchData(ctx context.Context, r *match) (*clouddata.ModuleData, error) {
	cfg := h.cloud.Load()
	if cfg == nil {
		return nil, clouddata.ErrDenied
	}
	k := r.serviceBuild
	if k.Environment == "" {
		k = serviceBuildKey{Game: r.room.Game, Environment: realmProduction, Version: r.room.Version}
		if e := h.db.QueryRowContext(ctx, `SELECT b.build_sha512 FROM service_builds b
 JOIN match_modules m ON m.game=b.game AND m.version=b.version AND m.wasm=b.wasm
 WHERE b.game=$1 AND b.version=$2 AND b.environment='production' LIMIT 1`, k.Game, k.Version).Scan(&k.SHA512); e != nil {
			return nil, clouddata.ErrDenied
		}
	}
	return clouddata.NewModuleData(k.Environment, k.Game, k.SHA512, 0, cfg.filesInspect, cfg.blobs)
}

// answerMatch runs a request of a match's module, each in its own transaction.
// Which game's data it reaches follows from the room, never from the request:
// a node can use only the data of the matches it was given.
func (h *hub) answerMatch(n *matchNode, r *match, f frame) {
	r.cloudMu.Lock()
	out := h.executeMatchCloud(r, f.Data, f.Size)
	r.cloudMu.Unlock()
	h.order(n, frame{Kind: "answer", Room: f.Room, ID: f.ID, Data: out.payload, Status: out.status, Error: nodeErrorName(out.err)})
}

func (h *hub) executeMatchCloud(r *match, request []byte, size int) (out cloudReply) {
	if len(request) < mailboxRequest || len(request) > cloudModuleMaxBuffer || size < cloudModuleMinBuffer || size > cloudModuleMaxBuffer {
		return cloudReply{err: invalidModule}
	}
	ctx, cancel := context.WithTimeout(context.Background(), cloudModuleTime)
	defer cancel()
	busy := cloudReply{status: 503} // the module may try again
	select {
	case h.cloudSlots <- struct{}{}:
		defer func() { <-h.cloudSlots }()
	case <-ctx.Done():
		return busy
	}
	r.mu.Lock()
	unverified := r.serviceBuild.Environment == "" && r.privateMatch
	r.mu.Unlock()
	if unverified {
		return cloudReply{status: 403}
	}
	if r.data == nil {
		d, e := h.matchData(ctx, r)
		if e != nil {
			return cloudReply{status: 403}
		}
		r.data = d
	}
	for try := 0; ; try++ {
		tx, e := h.db.BeginTx(ctx, nil)
		if e != nil {
			return busy
		}
		if e = r.data.Begin(ctx, tx); e == nil {
			out.payload, out.status, e = answerCloud(ctx, r.data, request, size)
		} else if e == clouddata.ErrDenied {
			out, e = cloudReply{status: 403}, nil
		}
		if e == nil && out.status == 200 {
			e = tx.Commit()
		}
		tx.Rollback()
		if e == invalidModule {
			return cloudReply{err: e}
		}
		if e == nil {
			return out
		}
		if !databaseDeadlock(e) || try == 3 {
			log.Printf("game %s: cloud request failed", r.room.Game)
			return busy
		}
	}
}
