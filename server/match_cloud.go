package main

import (
	"context"
	"log"
	"time"

	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

// A match or Runtime instance uses the same mailbox as a call from the game, but
// never waits: a request runs outside the match loop and its reply is one more
// event of that loop. Each request is its own transaction.
type matchCloud struct {
	mailbox *cloudMailbox
	data    *clouddata.ModuleData
	config  *gameCloudConfig
	replies chan cloudReply
	waiting bool
}

type cloudReply struct {
	payload []byte
	status  int
	err     error
}

const (
	matchCloudCPU   = 35 * time.Millisecond // the budget of one second
	matchCloudDrain = 3 * time.Second
)

func (c *matchCloud) replied() <-chan cloudReply {
	if c == nil {
		return nil
	}
	return c.replies
}

func (h *hub) openCloud(r *match) {
	if h.db == nil || r.machine == nil || !r.machine.hasRPC() {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	m, e := r.machine.mailbox(context.Background())
	if e != nil {
		log.Printf("game %s: no cloud mailbox: %v", r.room.Game, e)
		return
	}
	r.cloud = &matchCloud{mailbox: m, replies: make(chan cloudReply, 1)}
}

// matchData resolves whose data this match may use: the realm and build that
// its module came from. Sessions of older consoles have no realm; their modules
// are installed only from the signed Store catalog, so a public one is Production.
func (h *hub) matchData(ctx context.Context, r *match) (*gameCloudConfig, *clouddata.ModuleData, error) {
	cfg := h.cloud.Load()
	if cfg == nil {
		return nil, nil, clouddata.ErrDenied
	}
	k := r.serviceBuild
	if k.Environment == "" {
		k = serviceBuildKey{Game: r.room.Game, Environment: realmProduction, Version: r.room.Version}
		if e := h.db.QueryRowContext(ctx, `SELECT b.build_sha512 FROM service_builds b
 JOIN match_modules m ON m.game=b.game AND m.version=b.version AND m.wasm=b.wasm
 WHERE b.game=$1 AND b.version=$2 AND b.environment='production' LIMIT 1`, k.Game, k.Version).Scan(&k.SHA512); e != nil {
			return nil, nil, clouddata.ErrDenied
		}
	}
	d, e := clouddata.NewModuleData(k.Environment, k.Game, k.SHA512, 0, cfg.filesInspect, cfg.blobs)
	return cfg, d, e
}

func (h *hub) executeMatchCloud(r *match, legacyPrivate bool, request []byte) (out cloudReply) {
	c := r.cloud
	ctx, cancel := context.WithTimeout(context.Background(), cloudModuleTime)
	defer cancel()
	busy := cloudReply{status: 503} // the module may try again
	select {
	case h.cloudSlots <- struct{}{}:
		defer func() { <-h.cloudSlots }()
	case <-ctx.Done():
		return busy
	}
	if legacyPrivate {
		return cloudReply{status: 403}
	}
	if c.data == nil {
		_, d, e := h.matchData(ctx, r)
		if e != nil {
			return cloudReply{status: 403}
		}
		c.data = d
	}
	for try := 0; ; try++ {
		tx, e := h.db.BeginTx(ctx, nil)
		if e != nil {
			return busy
		}
		if e = c.data.Begin(ctx, tx); e == nil {
			out.payload, out.status, e = c.mailbox.answer(ctx, c.data, request)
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

// cloudPoll starts the module's next request, if it has one and none is running.
func (h *hub) cloudPoll(r *match) error {
	if r.cloud == nil || r.cloud.waiting || r.machine.module.IsClosed() {
		return nil
	}
	return h.cloudStep(r, nil, mailboxPoll)
}

func (h *hub) cloudReply(r *match, reply cloudReply) error {
	r.cloud.waiting = false
	if reply.err != nil {
		return reply.err
	}
	return h.cloudStep(r, reply.payload, reply.status)
}

func (h *hub) cloudStep(r *match, payload []byte, status int) error {
	v := r.machine
	if now := time.Now(); now.Sub(v.window) >= time.Second {
		v.window, v.spent = now, 0
	}
	if v.spent >= matchCloudCPU && status == mailboxPoll {
		return nil // the next event asks again
	}
	request, answer, cost, e := r.cloud.mailbox.step(context.Background(), payload, status, matchCloudCPU)
	v.spent += cost
	if v.measure != nil {
		v.measure(cost)
	}
	if e != nil {
		return e
	}
	if answer != nil {
		return invalidModule // nobody called
	}
	if request == nil {
		return nil
	}
	use := consumption{reads: 1}
	if request[0] == 2 || request[0] == 3 {
		use = consumption{writes: 1}
	}
	h.recordRoomUsage(r, 0, use)
	r.cloud.waiting = true
	private := r.serviceBuild.Environment == "" && r.privateMatch
	go func() { r.cloud.replies <- h.executeMatchCloud(r, private, request) }()
	return nil
}

// cloudDrain finishes what the module still wants to save, bounded in time. It
// also waits for a running request, which uses the module's data after the match.
func (h *hub) cloudDrain(r *match) {
	if r.cloud == nil {
		return
	}
	limit := time.NewTimer(matchCloudDrain)
	defer limit.Stop()
	live := !r.machine.module.IsClosed()
	if live {
		r.mu.Lock()
		r.machine.window = time.Time{} // the last save has a budget of its own
		live = h.cloudPoll(r) == nil
		r.mu.Unlock()
	}
	for r.cloud.waiting {
		select {
		case reply := <-r.cloud.replies:
			if !live {
				return
			}
			r.mu.Lock()
			live = h.cloudReply(r, reply) == nil
			r.mu.Unlock()
		case <-limit.C:
			log.Printf("game %s: last save did not finish", r.room.Game)
			return
		}
	}
}
