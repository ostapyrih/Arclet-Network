package main

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"
)

// One in-memory counter per exact build and one per logical realm, not per
// player/instance. Room traffic never waits for PostgreSQL, including on exit.
type scopedRuntimeMeter struct {
	mu    sync.Mutex
	lanes map[serviceBuildKey]*meter
}

func (m *scopedRuntimeMeter) record(k serviceBuildKey, players int, c consumption) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lanes == nil {
		m.lanes = map[serviceBuildKey]*meter{}
	}
	aggregate := k
	aggregate.SHA512, aggregate.Version = "", -1
	for _, scope := range []serviceBuildKey{k, aggregate} {
		lane := m.lanes[scope]
		if lane == nil {
			lane = &meter{}
			m.lanes[scope] = lane
		}
		lane.record(k.Game, players, c)
	}
}
func (m *scopedRuntimeMeter) flush(db *sql.DB) error {
	m.mu.Lock()
	snapshot := make(map[serviceBuildKey]*meter, len(m.lanes))
	for k, v := range m.lanes {
		snapshot[k] = v
	}
	m.mu.Unlock()
	var result error
	for k, v := range snapshot {
		if e := v.flushScope(db, &k); e != nil {
			result = errors.Join(result, e)
			continue
		}
		m.mu.Lock()
		v.mu.Lock()
		if len(v.totals) == 0 && len(v.live) == 0 && m.lanes[k] == v {
			delete(m.lanes, k)
		}
		v.mu.Unlock()
		m.mu.Unlock()
	}
	return result
}

// Overwrites only managed Runtime counters; historical version-only and
// Matchmaking counters never get relabelled as belonging to this environment.
func loadScopedRuntimeUsage(ctx context.Context, tx *sql.Tx, g *gameUsage, start, now time.Time) error {
	var ns, cpu float64
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(player_ns),0),coalesce(max(peak),0),
 coalesce(sum(ingress),0),coalesce(sum(egress),0),coalesce(sum(calls),0),coalesce(sum(compute_ns),0)
 FROM scoped_runtime_usage WHERE game=$1 AND environment=$2 AND build_sha512='' AND month=$3`,
		g.Game, g.Realm, start.Format("2006-01-02")).Scan(&ns, &g.Peak, &g.Ingress, &g.Egress, &g.Calls, &cpu); err != nil {
		return err
	}
	g.Minutes = ns / 6e10
	g.AvgCCU = ns / 1e9 / max(min(now.Sub(start), start.AddDate(0, 1, 0).Sub(start)).Seconds(), 0.001)
	g.ComputeSeconds = cpu / 1e9
	return nil
}
