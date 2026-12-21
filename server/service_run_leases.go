package main

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"
)

const serviceRunWindow = 15 * time.Second
const serviceRunLimit = 1024

type serviceRunLease struct {
	launch serviceLaunch
	end    time.Time
}

// Lease IDs are opaque continuations kept only within this worker, never
// returned to or accepted from clients as identities. A worker restart
// changes the namespace so stale DB queue rows cannot be reattached.
type serviceRunLeases struct {
	mu     sync.Mutex
	salt   string
	leases map[string]serviceRunLease
}

func (l *serviceRunLeases) grant(launch serviceLaunch, now time.Time) ([]byte, error) {
	k := launch.Build
	if !k.valid() || launch.AccountID < 1 || len(launch.Device) != 32 || len(launch.Session) != 32 ||
		!now.Before(launch.Until) || launch.input.Token != "" || launch.input.Device != "" {
		return nil, errDenied
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.leases == nil {
		l.leases = make(map[string]serviceRunLease)
		l.salt = secret(32)
	}
	for id, r := range l.leases {
		if !now.Before(r.end) {
			delete(l.leases, id)
		}
	}
	id := digest(fmt.Sprintf("arclet-service-run\x00%s\x00%s\x00%s\x00%d\x00%s\x00%d\x00%x\x00%x\x00%d\x00%d",
		l.salt, k.Game, k.Environment, k.Version, k.SHA512, launch.AccountID, launch.Device, launch.Session, launch.Slot, launch.Job))
	if _, ok := l.leases[string(id)]; !ok && len(l.leases) >= serviceRunLimit {
		return nil, errInstanceQuota
	}
	l.leases[string(id)] = serviceRunLease{launch: launch, end: minTime(launch.Until, now.Add(serviceRunWindow))}
	return id, nil
}

func (l *serviceRunLeases) proof(id []byte, account int64, k serviceBuildKey, now time.Time) (serviceLaunch, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.leases[string(id)]
	return r.launch, ok && r.launch.Build == k && r.launch.AccountID == account && now.Before(r.end)
}

func (l *serviceRunLeases) active(id []byte, account int64, k serviceBuildKey, now time.Time) bool {
	_, ok := l.proof(id, account, k, now)
	return ok
}

func (l *serviceRunLeases) hashes(k serviceBuildKey, now time.Time) [][]byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	var ids [][]byte
	for id, r := range l.leases {
		if r.launch.Build == k && now.Before(r.end) {
			ids = append(ids, []byte(id))
		}
	}
	return ids
}

// Consumers must call this inside their existing assignment transaction for
// each selected player, not just the caller. A queued search with a revoked
// Testers job cannot receive a newly committed room even before UDP expires.
func (l *serviceRunLeases) verify(ctx context.Context, tx *sql.Tx, id []byte, account int64, k serviceBuildKey, now time.Time) (serviceLaunch, error) {
	p, ok := l.proof(id, account, k, now)
	if !ok {
		return serviceLaunch{}, errDenied
	}
	return p.recheck(ctx, tx)
}

func (h *hub) roomSeatActive(r *match, s *seat, now time.Time) bool {
	if r.serviceBuild.Environment != "" {
		return h.servicePlay.active(s.hash, s.player, r.serviceBuild, now)
	}
	return !s.privateMatch || h.privatePlay.active(s.hash, s.player, r.room.Game, r.room.Version, "", now)
}

// The generic historical meter has no realm dimension. New test/build
// lanes must not enter the Store's legacy counters.
func (h *hub) recordRoomUsage(r *match, players int, cost consumption) {
	if r.serviceBuild.Environment != "" && r.instance != nil {
		if h.sampling(r) {
			r.profileIn += int64(cost.in)
			r.profileOut += int64(cost.out)
		}
		h.runtimeUsage.record(r.serviceBuild, players, cost)
		return
	}
	if r.serviceBuild.Environment == "" || r.serviceBuild.Environment == realmProduction {
		h.usage.record(r.room.Game, players, cost)
	}
}

// Both consumers use the same UDP hub, but will address different scoped
// rows. Their handlers must recheck the caller in the consuming transaction;
// neither handler may fall back to version-only SQL or implicit Store.
type scopedRoomOperation func(context.Context, serviceLaunch, request, *result) error

func (h *hub) gameServicesDispatch(host string, port int, queue, runtime scopedRoomOperation) serviceGameDispatcher {
	return func(ctx context.Context, launch serviceLaunch, in request) (result, error) {
		var out result
		if host == "" || port < 1 || port > 65535 || in.Version == nil || *in.Version != launch.Build.Version ||
			in.Game != launch.Build.Game || !validPrivateMultiplayerAction(in) {
			return out, errDenied
		}
		id, e := h.servicePlay.grant(launch, time.Now())
		if e != nil {
			return out, e
		}
		out.launch, out.player, out.session = &launch, launch.AccountID, id
		switch {
		case in.Action == "renew":
		case queueAction(in.Action) && queue != nil:
			e = queue(ctx, launch, in, &out)
		case instanceAction(in.Action) && runtime != nil:
			e = runtime(ctx, launch, in, &out)
		case in.Action == "sessionLeave":
			e = h.leaveServiceRoom(in.Code, out)
		default:
			e = errDenied
		}
		if out.Ticket != "" {
			out.MatchHost = host
			out.MatchPort = port
		}
		return out, e
	}
}

func (h *hub) leaveServiceRoom(code string, out result) error {
	if out.launch == nil {
		return errDenied
	}
	h.mu.RLock()
	r := h.rooms[strings.ToLower(code)]
	h.mu.RUnlock()
	if r == nil || r.serviceBuild != out.launch.Build {
		return errDenied
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, s := range r.players {
		if s != nil && s.player == out.player && equal(s.hash, out.session) {
			return h.drop(r, i)
		}
	}
	// A repeated leave, or a stale connection, must not affect another seat.
	return nil
}
