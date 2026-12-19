package main

import (
	"context"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/lib/pq"
)

var errQueueUnavailable = errors.New("automatic matchmaking is unavailable for this version")

type queueReply struct {
	State  string `json:"state"`
	Ticket string `json:"ticket,omitempty"`
}

type queuePlayer struct {
	id   int64
	hash []byte
}

func queueAction(s string) bool {
	switch s {
	case "queueJoin", "queuePoll", "queueCancel":
		return true
	}
	return false
}

func authorizeQueue(in request, uid int64, out *result) error {
	if in.Device == "" || in.Version == nil || *in.Version < 0 || *in.Version > 0xffffff || !gameID.MatchString(in.Game) ||
		(in.Action != "queueJoin" && !keyRE.MatchString(in.Code)) {
		return errConflict
	}
	out.player = uid
	out.session = digest(in.Token)
	return nil
}

// A single hub serves this deployment. A queue operation and ordinary Sessions
// admissions share the creation lock. SQL commits the whole roster together;
// a room only becomes reachable after that commit, never during allocation.
func (h *hub) queueRequest(ctx context.Context, in request, out *result) error {
	h.creation.Lock()
	defer h.creation.Unlock()
	select {
	case <-h.stop:
		return errQueueUnavailable
	default:
	}
	tx, e := h.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	v := *in.Version
	var transport string
	var seats int
	var enabled bool
	e = tx.QueryRowContext(ctx, `SELECT transport,seats,enabled
  FROM matchmaking_queues WHERE game=$1 AND version=$2 FOR UPDATE`, in.Game, v).Scan(&transport, &seats, &enabled)
	if e == sql.ErrNoRows {
		return errQueueUnavailable
	}
	if e != nil {
		return e
	}
	if out.privateMatch && transport != "wasm" {
		return errQueueUnavailable
	}
	// The first new request starts observational coverage for an old queue
	// even before the idle worker ticks; old ticket rows stay untracked.
	if _, e = tx.ExecContext(ctx, `UPDATE matchmaking_queues SET analytics_since=statement_timestamp()
 WHERE game=$1 AND version=$2 AND analytics_since IS NULL`, in.Game, v); e != nil {
		return e
	}
	if e = expireQueueTickets(ctx, tx, in.Game, v); e != nil {
		return e
	}
	var ticket string
	var room sql.NullString
	var hash []byte
	e = tx.QueryRowContext(ctx, `SELECT ticket,room,session_hash FROM matchmaking_tickets
  WHERE game=$1 AND version=$2 AND player=$3`, in.Game, v, out.player).Scan(&ticket, &room, &hash)
	if e != nil && e != sql.ErrNoRows {
		return e
	}
	if in.Action != "queueJoin" && (ticket == "" || ticket != in.Code || !equal(hash, out.session)) {
		out.Queue = &queueReply{State: "expired"}
		return tx.Commit()
	}
	if room.Valid {
		h.mu.RLock()
		r := h.rooms[room.String]
		h.mu.RUnlock()
		if r != nil && in.Action == "queueCancel" {
			r.mu.Lock()
			closed := r.closed || r.privateMatch != out.privateMatch
			room := r.room
			room.Started = r.sealed
			r.mu.Unlock()
			if !closed {
				out.Queue = &queueReply{State: "assigned", Ticket: ticket}
				out.Lobby = &room
				return tx.Commit()
			}
		}
		if r != nil {
			if in.Action != "queueCancel" && h.queuedAdmission(r, out, ticket) {
				if _, e = tx.ExecContext(ctx, `UPDATE matchmaking_tickets SET seen_at=now() WHERE ticket=$1`, ticket); e != nil {
					return e
				}
				return tx.Commit()
			}
			r.mu.Lock()
			for _, seat := range r.players {
				if !r.closed && seat != nil && seat.player == out.player {
					r.mu.Unlock()
					return errConflict // Resume the same match; never enqueue a second device.
				}
			}
			r.mu.Unlock()
		}
		if _, e = tx.ExecContext(ctx, `DELETE FROM matchmaking_tickets WHERE ticket=$1`, ticket); e != nil {
			return e
		}
		if in.Action != "queueJoin" {
			out.Queue = &queueReply{State: "ended"}
			return tx.Commit()
		}
		ticket = ""
	}
	if in.Action == "queueCancel" || !enabled {
		if ticket != "" {
			if in.Action == "queueCancel" && enabled {
				e = cancelQueueTicket(ctx, tx, ticket)
			} else {
				_, e = tx.ExecContext(ctx, `DELETE FROM matchmaking_tickets WHERE ticket=$1`, ticket)
			}
			if e != nil {
				return e
			}
		}
		state := "cancelled"
		if !enabled && in.Action != "queueCancel" {
			state = "disabled"
		}
		out.Queue = &queueReply{State: state}
		return tx.Commit()
	}
	if ticket != "" && !equal(hash, out.session) {
		// A second device can't displace a ticket while the first device session
		// is valid. An expired session must not block a fresh sign-in.
		var alive bool
		alive = h.privatePlay.active(hash, out.player, in.Game, v, "", time.Now())
		if !alive {
			if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM sessions WHERE digest=$1 AND account_id=$2 AND expires>now())`, hash, out.player).Scan(&alive); e != nil {
				return e
			}
		}
		if alive {
			return errConflict
		}
		if _, e = tx.ExecContext(ctx, `DELETE FROM matchmaking_tickets WHERE ticket=$1`, ticket); e != nil {
			return e
		}
		ticket = ""
	}
	if ticket == "" {
		ticket = secret(32)
		if _, e = tx.ExecContext(ctx, `INSERT INTO matchmaking_tickets(game,version,player,ticket,session_hash,analytics_tracked)
    VALUES($1,$2,$3,$4,$5,true)`, in.Game, v, out.player, ticket, out.session); e != nil {
			return e
		}
	} else if _, e = tx.ExecContext(ctx, `UPDATE matchmaking_tickets SET seen_at=now() WHERE ticket=$1`, ticket); e != nil {
		return e
	}
	out.Queue = &queueReply{State: "waiting", Ticket: ticket}
	roster, e := h.waitingRoster(ctx, tx, in, seats, out.privateMatch)
	if e != nil {
		return e
	}
	if len(roster) != seats {
		return tx.Commit()
	}
	r, e := h.makeQueuedRoom(ctx, tx, in, roster, transport, out.privateMatch)
	if e != nil {
		// No room, no consumed tickets. A later client poll can retry. If the
		// context/transaction failed, rollback instead of claiming placement.
		log.Printf("matchmaking room allocation unavailable (%s)", in.Game)
		return tx.Commit()
	}
	keep := false
	defer func() {
		if !keep && r.machine != nil {
			r.machine.close()
		}
	}()
	ids := make([]int64, 0, seats)
	for _, p := range roster {
		ids = append(ids, p.id)
	}
	// Commit assignment and one histogram observation per tracked ticket
	// together, before delivering any admission reply. Retries reuse it.
	var assigned int
	if e := tx.QueryRowContext(ctx, `WITH assigned AS (
 UPDATE matchmaking_tickets SET room=$4,seen_at=now()
 WHERE game=$1 AND version=$2 AND player=ANY($3) AND room IS NULL
 RETURNING game,version,analytics_tracked,
  least(600000,greatest(0,extract(epoch from statement_timestamp()-entered_at)*1000)::integer) AS wait_ms
 ), record AS (
 INSERT INTO matchmaking_outcomes(game,version,bucket,outcome,wait_ms,searches)
 SELECT game,version,date_trunc('hour',statement_timestamp(),'UTC'),'matched',wait_ms,count(*)
 FROM assigned WHERE analytics_tracked GROUP BY game,version,wait_ms`+queueOutcomeConflictSQL+`
 )
 SELECT count(*) FROM assigned`, in.Game, v, pq.Array(ids), r.room.Code).Scan(&assigned); e != nil {
		return e
	} else if assigned != seats {
		return errConflict
	}
	if _, e = tx.ExecContext(ctx, `UPDATE matchmaking_queues SET matched_count=matched_count+1,matched_players=matched_players+$4,
  total_wait_ms=total_wait_ms+(SELECT sum(greatest(0,extract(epoch from now()-entered_at)*1000)::bigint)
      FROM matchmaking_tickets WHERE game=$1 AND version=$2 AND room=$3)
  WHERE game=$1 AND version=$2`, in.Game, v, r.room.Code, seats); e != nil {
		return e
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	h.mu.Lock()
	h.rooms[r.room.Code] = r
	h.mu.Unlock()
	keep = true
	h.active.Add(1)
	go h.run(r)
	_ = h.queuedAdmission(r, out, ticket) // Caller needn't be part of the oldest compatible roster.
	return nil
}

func (h *hub) waitingRoster(ctx context.Context, tx *sql.Tx, in request, seats int, private bool) ([]queuePlayer, error) {
	var rows *sql.Rows
	var e error
	if private {
		eligible := h.privatePlay.hashes(in.Game, *in.Version, in.ServiceBuild, time.Now())
		if len(eligible) < seats {
			return nil, nil
		}
		rows, e = tx.QueryContext(ctx, `SELECT t.player,t.session_hash FROM matchmaking_tickets t
 WHERE t.game=$1 AND t.version=$2 AND t.room IS NULL AND t.session_hash=ANY($3::bytea[])
 ORDER BY t.entered_at,t.player LIMIT 96`, in.Game, *in.Version, pq.ByteaArray(eligible))
	} else {
		rows, e = tx.QueryContext(ctx, `SELECT t.player,t.session_hash FROM matchmaking_tickets t JOIN sessions s
 ON s.digest=t.session_hash AND s.account_id=t.player AND s.expires>now()
 WHERE t.game=$1 AND t.version=$2 AND t.room IS NULL
 ORDER BY t.entered_at,t.player LIMIT 96`, in.Game, *in.Version)
	}
	if e != nil {
		return nil, e
	}
	var candidates []queuePlayer
	for rows.Next() {
		var p queuePlayer
		if e = rows.Scan(&p.id, &p.hash); e != nil {
			rows.Close()
			return nil, e
		}
		candidates = append(candidates, p)
	}
	if e = rows.Err(); e != nil {
		rows.Close()
		return nil, e
	}
	rows.Close()
	if len(candidates) < seats {
		return nil, nil
	}
	ids := make([]int64, 0, len(candidates))
	for _, c := range candidates {
		ids = append(ids, c.id)
	}
	rows, e = tx.QueryContext(ctx, `SELECT actor,target FROM blocks WHERE actor=ANY($1) AND target=ANY($1)`, pq.Array(ids))
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	blocks := map[[2]int64]bool{}
	for rows.Next() {
		var a, b int64
		if e = rows.Scan(&a, &b); e != nil {
			return nil, e
		}
		blocks[[2]int64{a, b}] = true
		blocks[[2]int64{b, a}] = true
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	eligible := candidates[:0]
	for _, c := range candidates {
		if private {
			if h.privatePlay.active(c.hash, c.id, in.Game, *in.Version, in.ServiceBuild, time.Now()) {
				eligible = append(eligible, c)
			}
			continue
		}
		if e := checkDevelopment(ctx, tx, c.id, in); e == nil {
			eligible = append(eligible, c)
		} else if !errors.Is(e, errDenied) {
			return nil, e
		}
	}
	return compatibleRoster(eligible, blocks, seats), nil
}

func compatibleRoster(eligible []queuePlayer, blocks map[[2]int64]bool, seats int) []queuePlayer {
	// Try the oldest candidate first; a block between players must not
	// permanently stall everyone behind a head-of-queue ticket.
	for i := 0; i+seats <= len(eligible); i++ {
		roster := make([]queuePlayer, 0, seats)
		for _, c := range eligible[i:] {
			compatible := true
			for _, p := range roster {
				if blocks[[2]int64{c.id, p.id}] {
					compatible = false
					break
				}
			}
			if compatible {
				roster = append(roster, c)
				if len(roster) == seats {
					return roster
				}
			}
		}
	}
	return nil
}

func (h *hub) makeQueuedRoom(ctx context.Context, tx *sql.Tx, in request, roster []queuePlayer, transport string, private bool) (*match, error) {
	return h.makeQueueRoomForBuild(ctx, tx, in, roster, transport, private, serviceBuildKey{})
}

func (h *hub) makeQueueRoomForBuild(ctx context.Context, tx *sql.Tx, in request, roster []queuePlayer, transport string, private bool, key serviceBuildKey) (*match, error) {
	h.mu.RLock()
	full := len(h.rooms) >= maxRooms
	h.mu.RUnlock()
	if full {
		return nil, errQueueUnavailable
	}
	// Scope is a fixed game, exact version, default mode and home region.
	cfg := &sessionConfig{tag: "auto", mode: transport, capacity: len(roster)}
	r := &match{config: cfg, serviceBuild: key, queued: true, privateMatch: private, room: lobbyView{Code: secret(6), Game: in.Game, Version: *in.Version}, queue: make(chan packet, 96)}
	r.readyBy = time.Now().Add(25 * time.Second)
	if transport == "wasm" {
		var code []byte
		if key.Environment != "" {
			b, e := loadServiceBuild(ctx, tx, key)
			if e != nil {
				return nil, e
			}
			code = b.WASM
		} else if e := tx.QueryRowContext(ctx, `SELECT wasm FROM match_modules WHERE game=$1 AND version=$2`, in.Game, *in.Version).Scan(&code); e != nil {
			return nil, e
		}
		vm, e := newVM(code)
		if e != nil {
			return nil, e
		}
		r.machine = vm
		vm.persistent = true
		vm.measure = func(cost time.Duration) { h.recordRoomUsage(r, 0, consumption{calls: 1, cpu: int64(cost)}) }
		if e = vm.hook("arc_init", uint64(len(roster))); e != nil {
			vm.close()
			return nil, e
		}
		for i, p := range roster {
			if e = h.loadAdmission(r, p.id); e == nil {
				e = vm.hook("arc_accept", uint64(p.id), uint64(i))
			}
			if e != nil {
				vm.close()
				return nil, e
			}
		}
	}
	for i, p := range roster {
		r.players[i] = &seat{hash: p.hash, player: p.id, last: time.Now(), privateMatch: private}
	}
	return r, nil
}

// Repeated poll returns the same still-valid admission, not a second seat.
func (h *hub) queuedAdmission(r *match, out *result, ticket string) bool {
	return h.queuedSeat(r, out, ticket, true)
}

// A cancel that races with assignment reports the already committed room but
// never creates a transport key or publishes a route.
func (h *hub) queuedSeat(r *match, out *result, ticket string, admit bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	var expected serviceBuildKey
	if out.launch != nil {
		expected = out.launch.Build
	}
	if r.serviceBuild != expected || r.closed || !r.queued || r.privateMatch != out.privateMatch {
		return false
	}
	for i, s := range r.players {
		if s == nil || s.player != out.player || !equal(s.hash, out.session) {
			continue
		}
		if admit && len(s.key) == 0 {
			key, _ := hex.DecodeString(secret(32))
			id := sha512.Sum512(key)
			r.players[i] = &seat{key: key, hash: s.hash, privateMatch: s.privateMatch, id: le.Uint64(id[:8]), last: time.Now(), player: s.player}
			s = r.players[i]
			h.mu.Lock()
			h.routes[s.id] = r
			h.mu.Unlock()
		}
		room := r.room
		room.Started = r.sealed
		out.Queue = &queueReply{State: "assigned", Ticket: ticket}
		if admit {
			out.Ticket = hex.EncodeToString(s.key)
		}
		out.Lobby = &room
		out.Capacity = r.config.capacity
		return true
	}
	return false
}

// A new queue follows the signed Sessions build. A registered WASM module
// wins for dual-mode builds; otherwise the signed Relay flag must allow Relay.
// The same expression feeds the build picker and the write path.
const signedQueueTransportSQL = `CASE WHEN s.capacity BETWEEN 2 AND 32 THEN
  CASE WHEN s.wasm AND m.version IS NOT NULL THEN 'wasm' WHEN s.relay THEN 'relay' END
 END`

func queueSettings(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		uid, ok := sdkAccount(w, r, db)
		if !ok {
			return
		}
		game := r.PathValue("game")
		if !projectID.MatchString(game) || r.Header.Get("Sec-Fetch-Site") == "cross-site" || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "invalid request", 400)
			return
		}
		var in struct {
			Version     *int   `json:"version"`
			Enabled     *bool  `json:"enabled"`
			Environment string `json:"environment,omitempty"`
			BuildSHA512 string `json:"buildSHA512,omitempty"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || in.Version == nil || *in.Version < 0 || *in.Version > 0xffffff || in.Enabled == nil {
			http.Error(w, "invalid queue settings", 400)
			return
		}
		scoped := in.Environment != ""
		if scoped && !validServicesRealm(in.Environment) {
			http.Error(w, "invalid environment", 400)
			return
		}
		if in.BuildSHA512 != "" {
			k := serviceBuildKey{game, in.Environment, in.BuildSHA512, *in.Version}
			if !k.valid() {
				http.Error(w, "invalid exact build", 400)
				return
			}
			e := setServiceQueue(r.Context(), db, uid, k, *in.Enabled)
			if errors.Is(e, sql.ErrNoRows) {
				http.Error(w, "no compatible build for this project", 409)
				return
			}
			if e != nil {
				http.Error(w, "queue unavailable", 503)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if scoped && (in.Environment != realmProduction || servicesRealmScope(in.Environment).Matchmaking != scopeAvailable) {
			http.Error(w, "queue management unavailable in this environment", 409)
			return
		}
		// Old queues might have chosen fewer players or a different transport.
		// Do not reconfigure them, their counters or their tickets on a toggle.
		ctx := r.Context()
		tx, e := db.BeginTx(ctx, nil)
		if e != nil {
			http.Error(w, "queue unavailable", 503)
			return
		}
		defer tx.Rollback()
		res, e := tx.ExecContext(ctx, `INSERT INTO matchmaking_queues(game,version,transport,seats,enabled,analytics_since)
   SELECT s.game,s.version,coalesce(q.transport,policy.transport),coalesce(q.seats,s.capacity),$4::boolean,statement_timestamp()
   FROM session_policy s JOIN developer_projects p ON p.game=s.game
   LEFT JOIN matchmaking_queues q ON q.game=s.game AND q.version=s.version
   LEFT JOIN match_modules m ON m.game=s.game AND m.version=s.version
   CROSS JOIN LATERAL (SELECT `+signedQueueTransportSQL+` AS transport) policy
   WHERE s.game=$1 AND s.version=$2 AND p.owner_id=$3 AND (q.version IS NOT NULL OR policy.transport IS NOT NULL)
    AND (NOT $5::boolean OR (`+consoleStoreVersionSQL("s.game", "s.version")+`))
   ON CONFLICT(game,version) DO UPDATE SET enabled=excluded.enabled,
   analytics_since=coalesce(matchmaking_queues.analytics_since,excluded.analytics_since)`,
			game, *in.Version, uid, *in.Enabled, scoped)
		if e != nil {
			http.Error(w, "queue unavailable", 503)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			http.Error(w, "no compatible policy for this project and version", 409)
			return
		}
		if !*in.Enabled {
			// A developer toggle is not a player outcome. Keep old tickets and
			// assignments intact, but exclude the interrupted searches.
			if _, e = tx.ExecContext(ctx, `UPDATE matchmaking_tickets SET analytics_tracked=false
 WHERE game=$1 AND version=$2 AND room IS NULL AND analytics_tracked
  AND seen_at>=statement_timestamp()-`+queueWaitIdleSQL+`
  AND entered_at>=statement_timestamp()-`+queueWaitTotalSQL, game, *in.Version); e != nil {
				http.Error(w, "queue unavailable", 503)
				return
			}
		}
		if e = tx.Commit(); e != nil {
			http.Error(w, "queue unavailable", 503)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
