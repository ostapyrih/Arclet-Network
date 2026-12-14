package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"math/bits"
	"os"
	"strconv"
	"sync"
	"time"
)

// Allowlisted diagnostics only. Never retain error strings or game payloads.
type serviceIncident struct {
	At      time.Time
	Version int
	Kind    string
}
type incident struct {
	game string
	serviceIncident
}

var diagnostics struct {
	sync.Mutex
	events []incident
}

func reportFailure(game string, version int, kind string) {
	diagnostics.Lock()
	defer diagnostics.Unlock()
	if len(diagnostics.events) >= 256 {
		diagnostics.events = diagnostics.events[1:]
	}
	diagnostics.events = append(diagnostics.events, incident{game, serviceIncident{time.Now().UTC(), version, kind}})
}

type liveRoom struct {
	Version           int
	Mode              string
	Players, Capacity int
	Started           bool
}

func (h *hub) liveServices(g *gameUsage) {
	h.mu.RLock()
	var rooms []*match
	for _, r := range h.rooms {
		if r.room.Game == g.Game {
			rooms = append(rooms, r)
		}
	}
	h.mu.RUnlock()
	for _, r := range rooms {
		r.mu.Lock()
		if !r.closed {
			room := liveRoom{r.room.Version, "relay", bits.OnesCount32(r.mask()), 4, true}
			if r.machine != nil {
				room.Mode = "wasm"
			}
			if r.config != nil {
				room.Capacity = r.config.capacity
				room.Started = r.sealed
			} else if r.world != 0 {
				room.Capacity = 0
			}
			g.Rooms = append(g.Rooms, room)
		}
		r.mu.Unlock()
	}
	diagnostics.Lock()
	defer diagnostics.Unlock()
	for i := len(diagnostics.events) - 1; i >= 0 && len(g.Errors) < 12; i-- {
		if e := diagnostics.events[i]; e.game == g.Game {
			g.Errors = append(g.Errors, e.serviceIncident)
		}
	}
}
func services(ctx context.Context, tx *sql.Tx, g *gameUsage) error {
	g.Environment = "Production"
	if os.Getenv("ARCLET_ENV") == "development" {
		g.Environment = "Development"
	}
	g.StorageBudget, _ = strconv.ParseInt(os.Getenv("STORAGE_WARNING_BYTES"), 10, 64)
	var b []byte
	err := tx.QueryRowContext(ctx, `SELECT json_build_object(
 'versions',(SELECT json_agg(v ORDER BY v.version DESC) FROM (
 SELECT version,wasm,relay,capacity,player_create,can_save FROM session_policy WHERE game=$1
 UNION ALL SELECT version,true,false,capacity,false,false FROM match_modules m WHERE game=$1 AND NOT EXISTS(SELECT FROM session_policy s WHERE s.game=m.game AND s.version=m.version)) v),
 'queue',(SELECT count(*) FROM lobbies l WHERE game=$1 AND public_room AND started IS NULL AND EXISTS(SELECT FROM lobby_members WHERE room=l.code AND expires>now())),
 'collections',(SELECT json_agg(c ORDER BY c.bytes DESC) FROM (
 SELECT 'record' AS kind,collection,count(*) AS records,sum(octet_length(value)) AS bytes FROM game_records WHERE game=$1 GROUP BY collection
 UNION ALL SELECT 'shared','',count(*),sum(octet_length(value)) FROM shared_rpc WHERE game=$1 HAVING count(*)>0
 UNION ALL SELECT 'cloud','',count(*),sum(octet_length(value)) FROM cloud_saves WHERE game=$1 HAVING count(*)>0
 UNION ALL SELECT 'session','',count(*),sum(octet_length(state)) FROM session_saves WHERE game=$1 HAVING count(*)>0
 UNION ALL SELECT 'world','',count(*),sum(octet_length(state)) FROM worlds WHERE game=$1 HAVING count(*)>0) c),
 'achievements',(SELECT count(*) FROM achievements WHERE game=$1 AND progress=goal),
 'maxRecords',coalesce((SELECT max(n) FROM (SELECT count(*) n FROM game_records WHERE game=$1 GROUP BY owner_id) x),0)
 )`, g.Game).Scan(&b)
	g.Services = json.RawMessage(b)
	return err
}
