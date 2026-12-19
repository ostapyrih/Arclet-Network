package main

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"
)

const laneKeyWhere = "game=$1 AND environment=$2 AND version=$3 AND build_sha512=$4"
const laneOutcomeConflict = ` ON CONFLICT(queue_id,bucket,outcome,wait_ms)
 DO UPDATE SET searches=service_queue_outcomes.searches+excluded.searches`

func setServiceQueue(ctx context.Context, db *sql.DB, uid int64, k serviceBuildKey, enabled bool) error {
	if !k.valid() {
		return errDenied
	}
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var q int64
	e = tx.QueryRowContext(ctx, `INSERT INTO service_queues(game,environment,version,build_sha512,enabled)
 SELECT b.game,b.environment,b.version,b.build_sha512,$6 FROM service_builds b JOIN developer_projects p USING(game)
 WHERE b.game=$1 AND b.environment=$2 AND b.version=$3 AND b.build_sha512=$4 AND p.owner_id=$5 AND b.capacity>=2
 ON CONFLICT(game,environment,build_sha512,version) DO UPDATE SET enabled=excluded.enabled RETURNING id`,
		k.Game, k.Environment, k.Version, k.SHA512, uid, enabled).Scan(&q)
	if e != nil {
		return e
	}
	if !enabled {
		_, e = tx.ExecContext(ctx, "UPDATE service_queue_tickets SET tracked=false WHERE queue_id=$1 AND room IS NULL", q)
		if e != nil {
			return e
		}
	}
	return tx.Commit()
}

// Queue settings are opt-in and specific to an exact registered build. The
// developer does not select a lane in game code; the verified launch does.
func (h *hub) scopedQueueRequest(ctx context.Context, l serviceLaunch, in request, out *result) error {
	k := l.Build
	if out == nil || out.launch == nil || out.launch.Build != k || l.AccountID != out.player || in.Game != k.Game || in.Version == nil || *in.Version != k.Version || !queueAction(in.Action) {
		return errDenied
	}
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
	if _, e = h.servicePlay.verify(ctx, tx, out.session, out.player, k, time.Now()); e != nil {
		return e
	}
	var id int64
	var seats int
	var transport string
	var enabled bool
	e = tx.QueryRowContext(ctx, `SELECT q.id,b.capacity,CASE WHEN b.wasm IS NOT NULL THEN 'wasm' ELSE 'relay' END,q.enabled FROM service_queues q
 JOIN service_builds b USING(game,environment,version,build_sha512) WHERE `+laneKeyWhere+` FOR UPDATE OF q`, k.Game, k.Environment, k.Version, k.SHA512).Scan(&id, &seats, &transport, &enabled)
	if errors.Is(e, sql.ErrNoRows) {
		return errQueueUnavailable
	}
	if e != nil {
		return e
	}
	if e = expireLaneTickets(ctx, tx, id); e != nil {
		return e
	}
	var ticket string
	var room sql.NullString
	var hash []byte
	e = tx.QueryRowContext(ctx, "SELECT ticket,room,lease FROM service_queue_tickets WHERE queue_id=$1 AND player=$2", id, out.player).Scan(&ticket, &room, &hash)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	finish := func(state string) error { out.Queue = &queueReply{State: state}; return tx.Commit() }
	if in.Action != "queueJoin" && (ticket == "" || in.Code != ticket || !equal(hash, out.session)) {
		return finish("expired")
	}
	if ticket != "" && !equal(hash, out.session) {
		if _, err := h.servicePlay.verify(ctx, tx, hash, out.player, k, time.Now()); err == nil {
			return errConflict
		} else if !staleQueueProof(err) {
			return err
		}
		if _, e = tx.ExecContext(ctx, "DELETE FROM service_queue_tickets WHERE queue_id=$1 AND player=$2", id, out.player); e != nil {
			return e
		}
		ticket = ""
		room.Valid = false
	}
	if room.Valid {
		h.mu.RLock()
		r := h.rooms[room.String]
		h.mu.RUnlock()
		if r != nil && r.serviceBuild == k && h.queuedSeat(r, out, ticket, in.Action != "queueCancel") {
			if _, e = tx.ExecContext(ctx, "UPDATE service_queue_tickets SET seen_at=now() WHERE queue_id=$1 AND ticket=$2", id, ticket); e != nil {
				return e
			}
			return tx.Commit()
		}
		if _, e = tx.ExecContext(ctx, "DELETE FROM service_queue_tickets WHERE queue_id=$1 AND ticket=$2", id, ticket); e != nil {
			return e
		}
		if in.Action != "queueJoin" {
			return finish("ended")
		}
		ticket = ""
	}
	if in.Action == "queueCancel" || !enabled {
		if _, e = tx.ExecContext(ctx, `WITH x AS (DELETE FROM service_queue_tickets WHERE queue_id=$1 AND ticket=$2 AND room IS NULL RETURNING queue_id,tracked)
 INSERT INTO service_queue_outcomes SELECT queue_id,date_trunc('hour',statement_timestamp(),'UTC'),'cancelled',-1,1 FROM x WHERE tracked AND $3`+laneOutcomeConflict, id, ticket, enabled && in.Action == "queueCancel"); e != nil {
			return e
		}
		if in.Action == "queueCancel" {
			return finish("cancelled")
		}
		return finish("disabled")
	}
	if ticket == "" {
		ticket = secret(32)
		_, e = tx.ExecContext(ctx, "INSERT INTO service_queue_tickets(queue_id,player,ticket,lease) VALUES($1,$2,$3,$4)", id, out.player, ticket, out.session)
	} else {
		_, e = tx.ExecContext(ctx, "UPDATE service_queue_tickets SET seen_at=now() WHERE queue_id=$1 AND ticket=$2", id, ticket)
	}
	if e != nil {
		return e
	}
	out.Queue = &queueReply{State: "waiting", Ticket: ticket}
	roster, e := h.scopedWaitingRoster(ctx, tx, id, k, seats)
	if e != nil {
		return e
	}
	if len(roster) != seats {
		return tx.Commit()
	}
	r, e := h.makeQueueRoomForBuild(ctx, tx, in, roster, transport, false, k)
	if e != nil {
		if errors.Is(e, errQueueUnavailable) {
			return tx.Commit()
		}
		return e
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
	var n int
	e = tx.QueryRowContext(ctx, `WITH assigned AS (
 UPDATE service_queue_tickets SET room=$3,seen_at=now() WHERE queue_id=$1 AND player=ANY($2) AND room IS NULL
 RETURNING queue_id,tracked,least(600000,greatest(0,extract(epoch from statement_timestamp()-entered_at)*1000)::integer) AS ms
 ), histogram AS (
 INSERT INTO service_queue_outcomes SELECT queue_id,date_trunc('hour',statement_timestamp(),'UTC'),'matched',ms,count(*) FROM assigned WHERE tracked GROUP BY queue_id,ms`+laneOutcomeConflict+`
 ), metrics AS (UPDATE service_queues SET matched_count=matched_count+1,matched_players=matched_players+(SELECT count(*) FROM assigned),
 total_wait_ms=total_wait_ms+(SELECT coalesce(sum(ms),0) FROM assigned) WHERE id=$1) SELECT count(*) FROM assigned`, id, pq.Array(ids), r.room.Code).Scan(&n)
	if e != nil {
		return e
	}
	if n != seats {
		return errConflict
	}
	// An expired continuation cannot enter a fresh match even after slow WASM initialization.
	for _, p := range roster {
		if !h.servicePlay.active(p.hash, p.id, k, time.Now()) {
			return errDenied
		}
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
	h.queuedAdmission(r, out, ticket)
	return nil
}

func staleQueueProof(e error) bool { return errors.Is(e, errDenied) || errors.Is(e, sql.ErrNoRows) }
func (h *hub) scopedWaitingRoster(ctx context.Context, tx *sql.Tx, q int64, k serviceBuildKey, seats int) ([]queuePlayer, error) {
	leases := h.servicePlay.hashes(k, time.Now())
	if len(leases) < seats {
		return nil, nil
	}
	rows, e := tx.QueryContext(ctx, `SELECT player,lease FROM service_queue_tickets WHERE queue_id=$1 AND room IS NULL AND lease=ANY($2::bytea[])
 ORDER BY entered_at,player LIMIT 96`, q, pq.ByteaArray(leases))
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
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	var eligible []queuePlayer
	var ids []int64
	for _, p := range candidates {
		if _, e = h.servicePlay.verify(ctx, tx, p.hash, p.id, k, time.Now()); e == nil {
			eligible = append(eligible, p)
			ids = append(ids, p.id)
		} else if !staleQueueProof(e) {
			return nil, e
		}
	}
	if len(eligible) < seats {
		return nil, nil
	}
	rows, e = tx.QueryContext(ctx, "SELECT actor,target FROM blocks WHERE actor=ANY($1) AND target=ANY($1)", pq.Array(ids))
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	blocked := map[[2]int64]bool{}
	for rows.Next() {
		var a, b int64
		if e = rows.Scan(&a, &b); e != nil {
			return nil, e
		}
		blocked[[2]int64{a, b}] = true
		blocked[[2]int64{b, a}] = true
	}
	return compatibleRoster(eligible, blocked, seats), rows.Err()
}

func expireLaneTickets(ctx context.Context, tx *sql.Tx, q int64) error {
	_, e := tx.ExecContext(ctx, `WITH x AS (DELETE FROM service_queue_tickets WHERE queue_id=$1 AND `+queueExpiredSQL+`
 RETURNING queue_id,tracked,room,least(seen_at+`+queueWaitIdleSQL+`,entered_at+`+queueWaitTotalSQL+`) AS deadline)
 INSERT INTO service_queue_outcomes SELECT queue_id,date_trunc('hour',deadline,'UTC'),'expired',-1,count(*) FROM x
 WHERE tracked AND room IS NULL AND deadline>=date_trunc('hour',now(),'UTC')-`+queueRetentionSQL+` GROUP BY 1,2`+laneOutcomeConflict, q)
	return e
}

const serviceLaneQueueRowsSQL = `SELECT coalesce(json_agg(s ORDER BY s.version DESC,s.build_sha512),'[]'::json) FROM (
 SELECT b.version,b.build_sha512, CASE WHEN b.wasm IS NULL THEN 'relay' ELSE 'wasm' END AS transport,b.capacity AS seats,q.enabled,q.matched_count,
 CASE WHEN q.matched_players>0 THEN q.total_wait_ms/q.matched_players END AS average_wait_ms,
 (SELECT count(*) FROM service_queue_tickets t WHERE t.queue_id=q.id AND room IS NULL AND NOT ` + queueExpiredSQL + `) AS waiting
 FROM service_queues q JOIN service_builds b USING(game,environment,version,build_sha512) JOIN developer_projects p USING(game)
 WHERE q.game=$1 AND p.owner_id=$2 AND q.environment=$3) s`

func maintainLaneQueues(ctx context.Context, db *sql.DB) error {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	rows, e := tx.QueryContext(ctx, `SELECT q.id FROM service_queues q WHERE EXISTS(
 SELECT FROM service_queue_tickets WHERE queue_id=q.id AND `+queueExpiredSQL+`)
 ORDER BY q.id LIMIT 32 FOR UPDATE SKIP LOCKED`)
	if e != nil {
		return e
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return e
		}
		ids = append(ids, id)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, id := range ids {
		if e = expireLaneTickets(ctx, tx, id); e != nil {
			return e
		}
	}
	if _, e = tx.ExecContext(ctx, `DELETE FROM service_queue_outcomes WHERE ctid IN (
 SELECT ctid FROM service_queue_outcomes WHERE bucket<date_trunc('hour',now(),'UTC')-`+queueRetentionSQL+` ORDER BY bucket LIMIT 10000 FOR UPDATE SKIP LOCKED)`); e != nil {
		return e
	}
	return tx.Commit()
}
