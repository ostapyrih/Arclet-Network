package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const queueWaitIdleSQL = `interval '45 seconds'`
const queueWaitTotalSQL = `interval '10 minutes'`
const queueAssignedTTL = `interval '24 hours'`
const queueRetentionSQL = `interval '192 hours'`

const queueExpiredSQL = `((room IS NULL AND (seen_at<now()-` + queueWaitIdleSQL + ` OR entered_at<now()-` + queueWaitTotalSQL + `))
 OR (room IS NOT NULL AND seen_at<now()-` + queueAssignedTTL + `))`
const queueOutcomeConflictSQL = ` ON CONFLICT(game,version,bucket,outcome,wait_ms)
 DO UPDATE SET searches=matchmaking_outcomes.searches+excluded.searches`

// The caller holds the queue's SQL row lock. Count waiting TTL expirations once
// at their deadline, not at cleanup time. Assigned ticket cleanup is silent.
func expireQueueTickets(ctx context.Context, tx *sql.Tx, game string, version int) error {
	_, err := tx.ExecContext(ctx, `WITH removed AS (
 DELETE FROM matchmaking_tickets WHERE game=$1 AND version=$2 AND `+queueExpiredSQL+`
 RETURNING game,version,room,analytics_tracked,
   least(seen_at+`+queueWaitIdleSQL+`,entered_at+`+queueWaitTotalSQL+`) AS deadline
 )
 INSERT INTO matchmaking_outcomes(game,version,bucket,outcome,wait_ms,searches)
 SELECT game,version,date_trunc('hour',deadline,'UTC'),'expired',-1,count(*)
 FROM removed WHERE room IS NULL AND analytics_tracked
  AND deadline >= date_trunc('hour',now(),'UTC')-`+queueRetentionSQL+`
 GROUP BY game,version,date_trunc('hour',deadline,'UTC')`+queueOutcomeConflictSQL, game, version)
	return err
}

func cancelQueueTicket(ctx context.Context, tx *sql.Tx, ticket string) error {
	_, err := tx.ExecContext(ctx, `WITH removed AS (
 DELETE FROM matchmaking_tickets WHERE ticket=$1 AND room IS NULL
 RETURNING game,version,analytics_tracked
 )
 INSERT INTO matchmaking_outcomes(game,version,bucket,outcome,wait_ms,searches)
 SELECT game,version,date_trunc('hour',statement_timestamp(),'UTC'),'cancelled',-1,1
 FROM removed WHERE analytics_tracked`+queueOutcomeConflictSQL, ticket)
	return err
}

// Called by the existing managed hub maintenance loop, even with no traffic.
// The same queue row lock serializes with joins, heartbeat, allocation and
// owner toggles. A bounded idle batch skips queues handling a request.
func maintainMatchmaking(ctx context.Context, db *sql.DB) error {
	// Initialize coverage only from a new backend process, not in the SQL
	// migration that may run while the old process still serves requests.
	if _, err := db.ExecContext(ctx, `WITH untracked AS (
 SELECT game,version FROM matchmaking_queues WHERE analytics_since IS NULL
 ORDER BY game,version LIMIT 32 FOR UPDATE SKIP LOCKED
 )
 UPDATE matchmaking_queues q SET analytics_since=statement_timestamp()
 FROM untracked u WHERE q.game=u.game AND q.version=u.version`); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `WITH due AS (
 SELECT game,version FROM matchmaking_tickets WHERE `+queueExpiredSQL+` GROUP BY game,version
 )
 SELECT q.game,q.version FROM matchmaking_queues q JOIN due USING(game,version)
 ORDER BY q.game,q.version LIMIT 32 FOR UPDATE OF q SKIP LOCKED`)
	if err != nil {
		return err
	}
	type key struct {
		game    string
		version int
	}
	var pending []key
	for rows.Next() {
		var k key
		if err = rows.Scan(&k.game, &k.version); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, k)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, k := range pending {
		if err = expireQueueTickets(ctx, tx, k.game, k.version); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// The hourly boundary also bounds retention under a non-UTC DB timezone.
	_, err = db.ExecContext(ctx, `DELETE FROM matchmaking_outcomes WHERE ctid IN (
 SELECT ctid FROM matchmaking_outcomes
 WHERE bucket < date_trunc('hour',now(),'UTC')-`+queueRetentionSQL+`
 ORDER BY bucket LIMIT 10000 FOR UPDATE SKIP LOCKED)`)
	if err == nil {
		err = maintainLaneQueues(ctx, db)
	}
	return err
}

type queueAnalyticsBucket struct {
	Start     time.Time `json:"start"`
	Matched   int64     `json:"matched"`
	Cancelled int64     `json:"cancelled"`
	Expired   int64     `json:"expired"`
}

type queueAnalytics struct {
	BuildDigest   string                 `json:"build_sha512,omitempty"`
	Environment   string                 `json:"environment,omitempty"`
	Available     *bool                  `json:"available,omitempty"`
	Reason        string                 `json:"reason,omitempty"`
	Window        string                 `json:"window"`
	CoverageStart *time.Time             `json:"coverage_start"`
	Matched       int64                  `json:"matched"`
	Cancelled     int64                  `json:"cancelled"`
	Expired       int64                  `json:"expired"`
	P90WaitMS     *int                   `json:"p90_wait_ms"`
	Buckets       []queueAnalyticsBucket `json:"buckets"`
}

func queueWindow(now time.Time, window string) (time.Time, time.Duration, int, string) {
	now = now.UTC()
	if window == "7d" {
		return now.Truncate(24*time.Hour).AddDate(0, 0, -6), 24 * time.Hour, 7, "day"
	}
	return now.Truncate(time.Hour).Add(-23 * time.Hour), time.Hour, 24, "hour"
}

func readQueueAnalytics(ctx context.Context, db *sql.DB, uid int64, game string, version int, window string, storeOnly bool) (queueAnalytics, error) {
	out := queueAnalytics{Window: window}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var now time.Time
	var since sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT now(),q.analytics_since
 FROM developer_projects p
 LEFT JOIN matchmaking_queues q ON q.game=p.game AND q.version=$2
 WHERE p.game=$1 AND p.owner_id=$3 AND (q.version IS NOT NULL
 OR EXISTS(SELECT FROM session_policy s WHERE s.game=p.game AND s.version=$2)
 OR EXISTS(SELECT FROM developer_builds b WHERE b.project=p.game AND b.version=$2))
 AND (NOT $4::boolean OR (`+consoleStoreVersionSQL("p.game", "$2")+`))`, game, version, uid, storeOnly).Scan(&now, &since)
	if err != nil {
		return out, err
	}
	return queueHistogram(ctx, tx, out, now, since, `SELECT bucket,outcome,wait_ms,searches FROM matchmaking_outcomes WHERE game=$4 AND version=$5 AND bucket >= $1 AND bucket < $2`, game, version)
}

func readLaneAnalytics(ctx context.Context, db *sql.DB, uid int64, k serviceBuildKey, window string) (queueAnalytics, error) {
	out := queueAnalytics{Window: window, Environment: k.Environment, BuildDigest: k.SHA512}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var now time.Time
	var since sql.NullTime
	var id sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT now(),q.analytics_since,q.id FROM service_builds b JOIN developer_projects p USING(game)
 LEFT JOIN service_queues q USING(game,environment,version,build_sha512)
 WHERE b.game=$1 AND b.environment=$2 AND b.version=$3 AND b.build_sha512=$4 AND p.owner_id=$5`,
		k.Game, k.Environment, k.Version, k.SHA512, uid).Scan(&now, &since, &id)
	if err != nil {
		return out, err
	}
	return queueHistogram(ctx, tx, out, now, since, `SELECT bucket,outcome,wait_ms,searches FROM service_queue_outcomes WHERE queue_id=$4 AND bucket >= $1 AND bucket < $2`, id)
}

func queueHistogram(ctx context.Context, tx *sql.Tx, out queueAnalytics, now time.Time, since sql.NullTime, binSQL string, identity ...any) (queueAnalytics, error) {
	start, step, n, period := queueWindow(now, out.Window)
	out.Buckets = make([]queueAnalyticsBucket, n)
	for i := range out.Buckets {
		out.Buckets[i].Start = start.Add(time.Duration(i) * step)
	}
	if !since.Valid {
		return out, tx.Commit()
	}
	first := since.Time.UTC()
	out.CoverageStart = &first
	// Weighted exact discrete nearest rank over the anonymous millisecond
	// histogram. No raw search record or per-player timestamp is read.
	rows, err := tx.QueryContext(ctx, `WITH bins AS MATERIALIZED (
 `+binSQL+`
 ), waits AS (
 SELECT wait_ms,sum(searches) AS hits FROM bins WHERE outcome='matched' GROUP BY wait_ms
 ), ranked AS (
 SELECT wait_ms,sum(hits) OVER(ORDER BY wait_ms) AS cumulative,sum(hits) OVER() AS total FROM waits
 ), p90 AS (
 SELECT min(wait_ms) AS wait_ms FROM ranked WHERE cumulative*10>=total*9
 )
 SELECT date_trunc($3,bucket,'UTC'),
  coalesce(sum(searches) FILTER(WHERE outcome='matched'),0),
  coalesce(sum(searches) FILTER(WHERE outcome='cancelled'),0),
  coalesce(sum(searches) FILTER(WHERE outcome='expired'),0),
  (SELECT wait_ms FROM p90)
 FROM bins GROUP BY 1 ORDER BY 1`, append([]any{start, start.Add(time.Duration(n) * step), period}, identity...)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var b queueAnalyticsBucket
		var p90 sql.NullInt64
		if err = rows.Scan(&b.Start, &b.Matched, &b.Cancelled, &b.Expired, &p90); err != nil {
			return out, err
		}
		i := int(b.Start.Sub(start) / step)
		if i >= 0 && i < n {
			b.Start = b.Start.UTC()
			out.Buckets[i] = b
			out.Matched += b.Matched
			out.Cancelled += b.Cancelled
			out.Expired += b.Expired
		}
		if p90.Valid {
			value := int(p90.Int64)
			out.P90WaitMS = &value
		}
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func queueAnalyticsHTTP(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		uid, ok := sdkAccount(w, r, db)
		if !ok {
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		game, window := r.PathValue("game"), q.Get("window")
		version, parseErr := strconv.ParseUint(q.Get("version"), 10, 24)
		realm, realmErr := scopedServicesQuery(r)
		if err != nil || parseErr != nil || realmErr != nil || !projectID.MatchString(game) ||
			len(q["window"]) != 1 || len(q["version"]) != 1 || (window != "24h" && window != "7d") {
			http.Error(w, "invalid analytics range or build", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		digest, exact := q["buildSHA512"]
		k := serviceBuildKey{Game: game, Environment: realm, Version: int(version)}
		if exact {
			if len(digest) == 1 {
				k.SHA512 = digest[0]
			}
			if !k.valid() {
				http.Error(w, "invalid exact build", 400)
				return
			}
		}
		if !exact && realm != "" && (realm != realmProduction || servicesRealmScope(realm).Matchmaking != scopeAvailable) {
			owner, err := scopedProjectOwner(ctx, db, game, uid)
			if err != nil {
				http.Error(w, "queue analytics unavailable", http.StatusServiceUnavailable)
				return
			}
			if !owner {
				http.NotFound(w, r)
				return
			}
			unavailable := false
			reason := servicesRealmScope(realm).Matchmaking
			if reason == scopeAvailable {
				reason = "exact-build-required"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(queueAnalytics{Window: window, Environment: realm, Available: &unavailable,
				Reason: reason, Buckets: []queueAnalyticsBucket{}})
			return
		}
		var out queueAnalytics
		if exact {
			out, err = readLaneAnalytics(ctx, db, uid, k, window)
		} else {
			out, err = readQueueAnalytics(ctx, db, uid, game, int(version), window, realm != "")
		}
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "queue analytics unavailable", http.StatusServiceUnavailable)
			return
		}
		if realm != "" {
			available := true
			out.Environment, out.Available = realm, &available
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}
}
