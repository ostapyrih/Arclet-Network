package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/bits"
	"os"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Allowlisted diagnostics only. Never retain error strings or game payloads.
type serviceIncident struct {
	At      time.Time
	Version int
	Kind    string
	Reason  string `json:",omitempty"`
}
type incident struct {
	game string
	serviceIncident
}

var diagnostics struct {
	sync.Mutex
	events []incident
}

func runtimeFailureReason(err error) string {
	reason := "execution"
	switch {
	case errors.Is(err, errRuntimeUnavailable):
		reason = "module_unavailable"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, errRuntimeDeadline):
		reason = "timeout"
	case errors.Is(err, errRuntimeBudget):
		reason = "cpu_budget"
	case errors.Is(err, invalidModule):
		reason = "invalid_module"
	case errors.Is(err, errRuntimeReply):
		reason = "invalid_reply"
	}
	return reason
}

func reportFailure(game string, version int, kind string, err error) {
	reason := runtimeFailureReason(err)
	diagnostics.Lock()
	defer diagnostics.Unlock()
	if len(diagnostics.events) >= 256 {
		diagnostics.events = diagnostics.events[1:]
	}
	diagnostics.events = append(diagnostics.events, incident{game, serviceIncident{At: time.Now().UTC(), Version: version, Kind: kind, Reason: reason}})
}

type liveRoom struct {
	Version                     int
	Mode, Kind                  string
	Tag                         string `json:",omitempty"` // only a public, game-defined matchmaking tag
	Players, Capacity, Reserved int
	Started, Public, Joinable   bool
}

// Keep current socket snapshots distinct from per-month usage and legacy lobbies.
func (h *hub) liveServices(g *gameUsage) {
	h.mu.RLock()
	var rooms []*match
	for _, r := range h.rooms {
		if r.room.Game != g.Game {
			continue
		}
		if r.serviceBuild.Environment != "" {
			if r.serviceBuild.Environment == g.Realm || (g.Realm == "" && r.serviceBuild.Environment == realmProduction) {
				rooms = append(rooms, r)
			}
			continue
		}
		if g.Realm == "" || g.Realm == realmProduction && g.storeVersions[r.room.Version] {
			rooms = append(rooms, r)
		}
	}
	h.mu.RUnlock()
	g.Services.SnapshotAt = time.Now().UTC()
	for _, r := range rooms {
		r.mu.Lock()
		if !r.closed && r.config != nil && r.instance == nil && (g.Realm == "" || !r.privateMatch) {
			room := liveRoom{Version: r.room.Version, Mode: "relay", Players: bits.OnesCount32(r.mask()),
				Kind: "session", Public: r.room.Public}
			if r.machine != nil {
				room.Mode = "wasm"
			}
			room.Capacity = r.config.capacity
			room.Started = r.sealed
			for _, s := range r.players {
				if s != nil {
					room.Reserved++
				}
			}
			room.Joinable = room.Public && r.joinable(room.Reserved)
			if room.Public {
				room.Tag = r.config.tag
			}
			if room.Joinable {
				g.Services.JoinablePublicSessionCount++
			}
			g.Rooms = append(g.Rooms, room)
		}
		r.mu.Unlock()
	}
	sort.Slice(g.Rooms, func(i, j int) bool {
		a, b := g.Rooms[i], g.Rooms[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Version != b.Version {
			return a.Version > b.Version
		}
		if a.Tag != b.Tag {
			return a.Tag < b.Tag
		}
		if a.Mode != b.Mode {
			return a.Mode < b.Mode
		}
		if a.Joinable != b.Joinable {
			return a.Joinable
		}
		if a.Players != b.Players {
			return a.Players > b.Players
		}
		return a.Reserved > b.Reserved
	})

	diagnostics.Lock()
	defer diagnostics.Unlock()
	for i := len(diagnostics.events) - 1; i >= 0 && len(g.Errors) < 12; i-- {
		if e := diagnostics.events[i]; e.game == g.Game && (g.Realm == "" || g.storeVersions[e.Version]) {
			g.Errors = append(g.Errors, e.serviceIncident)
		}
	}
}

type gameServices struct {
	Scope                      *serviceRealmScope `json:"scope,omitempty"`
	TestAchievementBuilds      *[]scopedTestBuild `json:"testAchievementBuilds,omitempty"`
	Queues                     json.RawMessage    `json:"queues,omitempty"`
	Versions                   json.RawMessage    `json:"versions"`
	Collections                json.RawMessage    `json:"collections"`
	JoinablePublicSessionCount int                `json:"joinablePublicSessionCount"`
	Achievements               *int64             `json:"achievements"`
	UsageMonth                 string             `json:"usageMonth"`
	SnapshotAt                 time.Time          `json:"snapshotAt"`
	Releases                   json.RawMessage    `json:"releases"`
}

const serviceReleasesSQL = `WITH registered AS (
 SELECT coalesce(s.version,m.version) AS version, coalesce(s.wasm,m.wasm IS NOT NULL) AS wasm,
  coalesce(s.relay,false) AS relay, coalesce(s.capacity,0) AS capacity,
  coalesce(s.player_create,false) AS player_create,
  m.rpc,m.version IS NOT NULL AS wasm_registered,s.version IS NOT NULL AS has_policy,
  (` + signedQueueTransportSQL + `) IS NOT NULL AS queue_eligible,
  CASE WHEN s.version IS NOT NULL THEN 'sessions' ELSE 'unconfigured' END AS kind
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
  CASE WHEN b.policy<>0 OR r.has_policy THEN 'sessions' ELSE coalesce(r.kind,'unconfigured') END AS kind,
  CASE WHEN b.policy<>0 OR r.has_policy
    THEN coalesce(r.has_policy AND (NOT r.wasm OR r.wasm_registered),false)
    ELSE coalesce(r.wasm_registered,false) END AS registered,
  coalesce(r.wasm_registered,false) AS wasm_registered, r.rpc, coalesce(b.published,false) AS published,
  coalesce(r.queue_eligible,false) AS queue_eligible,
  EXISTS(SELECT FROM development_modules d WHERE d.game=$1 AND d.version=r.version) AS test_registration,
  (SELECT d.sha512 FROM development_modules d JOIN developer_projects p ON p.game=d.game
   WHERE $2 AND d.game=$1 AND d.version=r.version AND p.owner_id=$3) AS development_build_sha512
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
 SELECT version,wasm,relay,capacity,player_create FROM session_policy WHERE game=$1
 UNION ALL SELECT version,true,false,0,false FROM match_modules m WHERE game=$1 AND NOT EXISTS(SELECT FROM session_policy s WHERE s.game=m.game AND s.version=m.version)) v),
 'collections',(SELECT json_agg(c ORDER BY c.bytes DESC) FROM (
 SELECT 'shared' AS kind,'' AS collection,count(*) AS records,sum(octet_length(value)) AS bytes FROM shared_rpc WHERE game=$1 HAVING count(*)>0
 UNION ALL SELECT 'cloud','',count(*),sum(size_bytes) FROM cloud_saves WHERE game=$1 HAVING count(*)>0
) c),
 'achievements',(SELECT count(*) FROM achievements WHERE game=$1 AND progress=goal)
 )`, g.Game).Scan(&b)
	if err != nil {
		return err
	}
	var s gameServices
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	s.UsageMonth = month
	if err := tx.QueryRowContext(ctx, serviceReleasesSQL, g.Game, dev, uid).Scan(&s.Releases); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, queueRowsSQL, g.Game, uid).Scan(&s.Queues); err != nil {
		return err
	}
	g.Services = &s
	return nil
}

const queueRowsSQLBase = `SELECT coalesce(json_agg(q ORDER BY q.version DESC),'[]'::json) FROM (
   SELECT m.version,m.transport,m.seats,m.enabled,m.matched_count,
    CASE WHEN m.matched_players=0 THEN NULL ELSE m.total_wait_ms/m.matched_players END AS average_wait_ms,
    (SELECT count(*) FROM matchmaking_tickets t JOIN sessions s ON s.digest=t.session_hash AND s.expires>now()
       WHERE t.game=m.game AND t.version=m.version AND t.room IS NULL AND t.seen_at>now()-interval '45 seconds'
       AND t.entered_at>now()-interval '10 minutes') AS waiting
   FROM matchmaking_queues m JOIN developer_projects p ON p.game=m.game
   WHERE m.game=$1 AND p.owner_id=$2`
const queueRowsSQL = queueRowsSQLBase + `) q`

var scopedQueueRowsSQL = queueRowsSQLBase + ` AND ` + consoleStoreVersionSQL("m.game", "m.version") + `) q`
