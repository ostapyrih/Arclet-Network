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

// Keep current socket snapshots distinct from per-month usage and legacy lobbies.
func (h *hub) liveServices(g *gameUsage) {
	h.mu.RLock()
	var rooms []*match
	for _, r := range h.rooms {
		if r.room.Game == g.Game {
			rooms = append(rooms, r)
		}
	}
	h.mu.RUnlock()
	g.Services.SnapshotAt = time.Now().UTC()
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
				if r.room.Public {
					var used int
					for _, s := range r.players {
						if s != nil {
							used++
						}
					}
					if r.joinable(used) {
						g.Services.JoinablePublicSessionCount++
					}
				}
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

type gameServices struct {
	Versions                   json.RawMessage `json:"versions"`
	Collections                json.RawMessage `json:"collections"`
	Queue                      int             `json:"queue"` // Legacy compatibility.
	LegacyPublicLobbyCount     int             `json:"legacyPublicLobbyCount"`
	JoinablePublicSessionCount int             `json:"joinablePublicSessionCount"`
	Achievements               int64           `json:"achievements"`
	MaxRecords                 int64           `json:"maxRecords"`
	UsageMonth                 string          `json:"usageMonth"`
	SnapshotAt                 time.Time       `json:"snapshotAt"`
	Releases                   json.RawMessage `json:"releases"`
}

const serviceReleasesSQL = `WITH registered AS (
 SELECT coalesce(s.version,m.version) AS version, coalesce(s.wasm,m.wasm IS NOT NULL) AS wasm,
  coalesce(s.relay,false) AS relay, coalesce(s.capacity,m.capacity,0) AS capacity,
  coalesce(s.player_create,m.player_servers,false) AS player_create,
  coalesce(s.can_save,m.capacity>0,false) AS can_save,
  m.rpc,m.version IS NOT NULL AS wasm_registered,s.version IS NOT NULL AS has_policy,
  CASE WHEN s.version IS NOT NULL THEN 'sessions' WHEN m.capacity>0 THEN 'world' ELSE 'legacy' END AS kind
 FROM (SELECT * FROM session_policy WHERE game=$1) s
 FULL JOIN (SELECT * FROM match_modules WHERE game=$1) m USING(version)
), builds AS (
 SELECT DISTINCT ON (b.version) b.version,b.policy,strpos(b.architectures,'WASM')>0 AS wasm,
  (` + storeReleasedBuild + `) AS published
 FROM developer_builds b WHERE b.project=$1
  AND (b.policy<>0 OR strpos(b.architectures,'WASM')>0)
  AND ((` + storeReleasedBuild + `) OR EXISTS(SELECT FROM developer_projects p WHERE p.game=b.project AND p.owner_id=$3))
 ORDER BY b.version,published DESC,b.created_at DESC,b.sha512
), versions AS (
 SELECT coalesce(r.version,b.version) AS version,
  coalesce(r.wasm,b.wasm,false) AS wasm,
  coalesce(r.relay,(b.policy&2)<>0,false) AS relay,
  coalesce(r.capacity,(b.policy>>8)&255,0) AS capacity,
  coalesce(r.player_create,(b.policy&1)<>0,false) AS player_create,
  coalesce(r.can_save,(b.policy&8)<>0,false) AS can_save,
  CASE WHEN b.policy<>0 OR r.has_policy THEN 'sessions' ELSE coalesce(r.kind,'legacy') END AS kind,
  CASE WHEN b.policy<>0 OR r.has_policy
    THEN coalesce(r.has_policy AND (NOT r.wasm OR r.wasm_registered),false)
    ELSE coalesce(r.wasm_registered,false) END AS registered,
  coalesce(r.wasm_registered,false) AS wasm_registered, r.rpc, coalesce(b.published,false) AS published,
  EXISTS(SELECT FROM development_modules d WHERE d.game=$1 AND d.version=r.version) AS test_registration
 FROM registered r FULL JOIN builds b USING(version)
)
 SELECT coalesce(json_agg(jsonb_strip_nulls(to_jsonb(v) - 'test_registration') ||
  jsonb_build_object('rpc',v.rpc,'stage',CASE
    WHEN v.test_registration AND v.registered THEN 'development'
    WHEN v.published OR (NOT $2 AND v.registered) THEN 'production'
    ELSE 'unregistered' END) ||
  CASE WHEN v.test_registration AND v.registered THEN jsonb_build_object('registered_from','development')
   WHEN NOT $2 AND v.registered THEN jsonb_build_object('registered_from','store')
   ELSE '{}'::jsonb END ORDER BY v.version DESC),'[]'::json)
 FROM versions v`

func services(ctx context.Context, tx *sql.Tx, g *gameUsage, month string, uid int64) error {
	dev := os.Getenv("ARCLET_ENV") == "development"
	g.Environment = "Production"
	if dev {
		g.Environment = "Development"
	}
	g.StorageBudget, _ = strconv.ParseInt(os.Getenv("STORAGE_WARNING_BYTES"), 10, 64)
	var b []byte
	err := tx.QueryRowContext(ctx, `SELECT json_build_object(
 'versions',(SELECT json_agg(v ORDER BY v.version DESC) FROM (
 SELECT version,wasm,relay,capacity,player_create,can_save FROM session_policy WHERE game=$1
 UNION ALL SELECT version,true,false,capacity,player_servers,capacity>0 FROM match_modules m WHERE game=$1 AND NOT EXISTS(SELECT FROM session_policy s WHERE s.game=m.game AND s.version=m.version)) v),
 'queue',(SELECT count(*) FROM lobbies l WHERE game=$1 AND public_room AND started IS NULL AND EXISTS(SELECT FROM lobby_members WHERE room=l.code AND expires>now())),
 'collections',(SELECT json_agg(c ORDER BY c.bytes DESC) FROM (
 SELECT 'record' AS kind,collection,count(*) AS records,sum(octet_length(value)) AS bytes FROM game_records WHERE game=$1 GROUP BY collection
 UNION ALL SELECT 'shared','',count(*),sum(octet_length(value)) FROM shared_rpc WHERE game=$1 HAVING count(*)>0
 UNION ALL SELECT 'cloud','',count(*),sum(size_bytes) FROM cloud_saves WHERE game=$1 HAVING count(*)>0
 UNION ALL SELECT 'session','',count(*),sum(octet_length(state)) FROM session_saves WHERE game=$1 HAVING count(*)>0
 UNION ALL SELECT 'world','',count(*),sum(octet_length(state)) FROM worlds WHERE game=$1 HAVING count(*)>0) c),
 'achievements',(SELECT count(*) FROM achievements WHERE game=$1 AND progress=goal),
 'maxRecords',coalesce((SELECT max(n) FROM (SELECT count(*) n FROM game_records WHERE game=$1 GROUP BY owner_id) x),0)
 )`, g.Game).Scan(&b)
	if err != nil {
		return err
	}
	var s gameServices
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	s.UsageMonth = month
	s.LegacyPublicLobbyCount = s.Queue
	if err := tx.QueryRowContext(ctx, serviceReleasesSQL, g.Game, dev, uid).Scan(&s.Releases); err != nil {
		return err
	}
	g.Services = &s
	return nil
}
