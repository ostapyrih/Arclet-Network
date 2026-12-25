package main

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"
)

var privateHostName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,62})(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,62}))+$`)

func privateMatchHost(host string) bool {
	return net.ParseIP(host) != nil || (len(host) <= 253 && privateHostName.MatchString(host))
}

const privateMatchHeartbeatWindow = 15 * time.Second
const privateMatchLeaseLimit = 1024

type privateMatchLease struct {
	actor       int64
	game, build string
	version     int
	end         time.Time
}

// In-memory continuity identifiers are never reusable identity credentials.
// A worker restart loses all private leases; stale DB queue rows do not match.
type privateMatchLeases struct {
	mu      sync.Mutex
	entries map[string]privateMatchLease
}

func (l *privateMatchLeases) grant(a privateMultiplayerAdmission, now time.Time) ([]byte, error) {
	g := a.scope
	if !g.valid() || a.actor < 1 || g.LaunchID < 1 || !keyRE.MatchString(a.deviceAlias) || !now.Before(a.until) {
		return nil, errDenied
	}
	key := digest(fmt.Sprintf("arclet-private-match\x00%d\x00%d\x00%d\x00%d\x00%s\x00%s\x00%s",
		a.actor, g.LaunchID, *g.Slot, *g.Version, a.deviceAlias, g.Game, g.Hash))
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.entries == nil {
		l.entries = make(map[string]privateMatchLease)
	}
	for id, b := range l.entries {
		if !now.Before(b.end) {
			delete(l.entries, id)
		}
	}
	if _, exists := l.entries[string(key)]; !exists && len(l.entries) >= privateMatchLeaseLimit {
		return nil, errInstanceQuota
	}
	l.entries[string(key)] = privateMatchLease{
		actor: a.actor, game: g.Game, build: g.Hash, version: *g.Version, end: minTime(a.until, now.Add(privateMatchHeartbeatWindow)),
	}
	return key, nil
}

func (l *privateMatchLeases) active(key []byte, actor int64, game string, version int, build string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.entries[string(key)]
	return ok && b.actor == actor && b.game == game && b.version == version && (build == "" || b.build == build) && now.Before(b.end)
}

func (l *privateMatchLeases) hashes(game string, version int, build string, now time.Time) [][]byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	var keys [][]byte
	for key, b := range l.entries {
		if b.game == game && b.version == version && b.build == build && now.Before(b.end) {
			keys = append(keys, []byte(key))
		}
	}
	return keys
}

func (h *hub) privateMultiplayerDispatch(host string) privateMultiplayerDispatch {
	return func(ctx context.Context, a privateMultiplayerAdmission, in request) (result, error) {
		if in.Game != a.scope.Game || in.Version == nil || a.scope.Version == nil || *in.Version != *a.scope.Version ||
			!validPrivateMultiplayerAction(in) || !privateMatchHost(host) {
			return result{}, errDenied
		}
		id, err := h.privatePlay.grant(a, time.Now())
		if err != nil {
			return result{}, err
		}
		out := result{player: a.actor, session: id, privateMatch: true}
		switch {
		case in.Action == "renew":
			return out, nil
		case queueAction(in.Action):
			in.ServiceBuild = a.scope.Hash
			err = h.queueRequest(ctx, in, &out)
		case instanceAction(in.Action):
			err = h.instanceRequest(ctx, in, &out)
		case in.Action == "sessionLeave":
			in.Code = strings.ToLower(in.Code)
			err = h.sessionRequest(ctx, in, &out)
		default:
			return result{}, errDenied
		}
		if out.Ticket != "" {
			out.destination(host, 0)
		}
		return out, err
	}
}
