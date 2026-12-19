package main

import (
	"context"
	"database/sql"
	"log"
	"sync"
	"time"
)

// Record successful service operations. No player identifiers or packet contents.
type consumption struct {
	in, out, calls, cpu, reads, writes int64
}
type period struct{ game, month string }
type series struct {
	consumption
	id       string
	playerNS int64
	peak     int
}
type presence struct {
	at    time.Time
	count int
}
type meter struct {
	mu     sync.Mutex
	live   map[string]presence
	totals map[period]series
}

func (m *meter) record(game string, delta int, c consumption) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.add(game, delta, c, time.Now().UTC())
}
func monthStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}
func (m *meter) add(game string, delta int, c consumption, now time.Time) {
	if m.live == nil {
		m.live = map[string]presence{}
		m.totals = map[period]series{}
	}
	p := m.live[game]
	if p.count == 0 {
		p.at = now
	}
	if now.Before(p.at) {
		now = p.at
	}
	for {
		start := monthStart(p.at)
		key := period{game, start.Format("2006-01-02")}
		s := m.totals[key]
		if s.id == "" {
			s.id = secret(16)
		}
		end := start.AddDate(0, 1, 0)
		s.peak = max(s.peak, p.count)
		if !now.Before(end) {
			s.playerNS += int64(end.Sub(p.at)) * int64(p.count)
			m.totals[key] = s
			p.at = end
			continue
		}
		s.playerNS += int64(now.Sub(p.at)) * int64(p.count)
		p.at = now
		p.count += delta
		s.peak = max(s.peak, p.count)
		s.in += c.in
		s.out += c.out
		s.calls += c.calls
		s.cpu += c.cpu
		s.reads += c.reads
		s.writes += c.writes
		m.totals[key] = s
		if p.count == 0 {
			delete(m.live, game)
		} else {
			m.live[game] = p
		}
		break
	}
}

// Snapshot outside the database transaction so UDP never waits on SQL.
// Replaying a series after an ambiguous commit replaces its previous totals.
func (m *meter) flush(db *sql.DB) error { return m.flushScope(db, nil) }
func (m *meter) flushScope(db *sql.DB, scope *serviceBuildKey) error {
	m.mu.Lock()
	now := time.Now().UTC()
	for game := range m.live {
		m.add(game, 0, consumption{}, now)
	}
	batch := make(map[period]series, len(m.totals))
	for k, v := range m.totals {
		batch[k] = v
	}
	m.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, s := range batch {
		if scope == nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO service_usage VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
 ON CONFLICT(game,month,series) DO UPDATE SET player_ns=excluded.player_ns,peak=excluded.peak,
 ingress=excluded.ingress,egress=excluded.egress,calls=excluded.calls,compute_ns=excluded.compute_ns,
 reads=excluded.reads,writes=excluded.writes`, k.game, k.month, s.id, s.playerNS, s.peak, s.in, s.out, s.calls, s.cpu, s.reads, s.writes)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO scoped_runtime_usage(game,environment,build_sha512,version,month,series,player_ns,peak,ingress,egress,calls,compute_ns)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
ON CONFLICT(game,environment,build_sha512,month,series) DO UPDATE SET player_ns=excluded.player_ns,peak=excluded.peak,ingress=excluded.ingress,egress=excluded.egress,calls=excluded.calls,compute_ns=excluded.compute_ns`,
				scope.Game, scope.Environment, scope.SHA512, scope.Version, k.month, s.id, s.playerNS, s.peak, s.in, s.out, s.calls, s.cpu)
		}
		if err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, s := range batch {
		if m.totals[k] == s && (m.live[k.game].count == 0 || k.month != monthStart(now).Format("2006-01-02")) {
			delete(m.totals, k)
		}
	}
	return nil
}
func (h *hub) collect() {
	defer h.active.Done()
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if err := h.runtimeUsage.flush(h.db); err != nil {
				log.Print("Runtime usage checkpoint failed")
			}
			if err := h.usage.flush(h.db); err != nil {
				log.Print("usage checkpoint failed")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			if err := maintainMatchmaking(ctx, h.db); err != nil {
				log.Print("matchmaking maintenance failed")
			}
			cancel()
		case <-h.stop:
			return
		}
	}
}

type gameUsage struct {
	Realm                                               string `json:",omitempty"`
	storeVersions                                       map[int]bool
	Environment                                         string
	Services                                            *gameServices `json:",omitempty"`
	Rooms                                               []liveRoom
	Errors                                              []serviceIncident
	StorageBudget                                       int64
	Game                                                string
	Minutes, AvgCCU, ComputeSeconds                     float64
	Peak, Ingress, Egress, Calls, Reads, Writes, Stored int64
}

func usageReport(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if in.Device != "" {
		return errDenied
	}
	now := time.Now().UTC()
	start := monthStart(now)
	if in.Code != "" {
		t, err := time.Parse("2006-01", in.Code)
		if err != nil || t.After(start) || t.Year() < 2000 {
			return errConflict
		}
		start = t
	}
	out.Code = start.Format("2006-01")
	if in.Environment != "" {
		if !validServicesRealm(in.Environment) || !projectID.MatchString(in.Game) {
			return errConflict
		}
		return scopedUsageReport(ctx, tx, uid, in, out, start, now)
	}
	elapsed := min(now.Sub(start), start.AddDate(0, 1, 0).Sub(start)).Seconds()
	rows, err := tx.QueryContext(ctx, `SELECT d.game,coalesce(sum(u.player_ns),0),coalesce(max(u.peak),0),
 coalesce(sum(u.ingress),0),coalesce(sum(u.egress),0),coalesce(sum(u.calls),0),coalesce(sum(u.compute_ns),0),
 coalesce(sum(u.reads),0),coalesce(sum(u.writes),0),
 (SELECT coalesce(sum(octet_length(value)),0) FROM game_records WHERE game=d.game AND collection='rpc') +
 (SELECT coalesce(sum(octet_length(value)),0) FROM shared_rpc WHERE game=d.game) +
 (SELECT coalesce(sum(size_bytes),0) FROM cloud_saves WHERE game=d.game)
 FROM (SELECT game FROM game_developers WHERE account_id=$1
       UNION SELECT game FROM developer_projects WHERE owner_id=$1) d
 LEFT JOIN service_usage u ON u.game=d.game AND u.month=$2
 WHERE ($3='' OR d.game=$3) GROUP BY d.game ORDER BY d.game`, uid, start.Format("2006-01-02"), in.Game)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var g gameUsage
		var ns, cpu float64
		if err = rows.Scan(&g.Game, &ns, &g.Peak, &g.Ingress, &g.Egress, &g.Calls, &cpu, &g.Reads, &g.Writes, &g.Stored); err != nil {
			return err
		}
		g.Minutes = ns / 6e10
		g.AvgCCU = ns / 1e9 / max(elapsed, 0.001)
		g.ComputeSeconds = cpu / 1e9
		out.Usage = append(out.Usage, g)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if in.Game != "" && len(out.Usage) == 1 {
		return services(ctx, tx, &out.Usage[0], out.Code, uid)
	}
	return nil
}

func scopedUsageReport(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result, start, now time.Time) error {
	var authorized bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM developer_projects WHERE game=$1 AND owner_id=$2)
 OR EXISTS(SELECT FROM game_developers WHERE game=$1 AND account_id=$2)`, in.Game, uid).Scan(&authorized); err != nil {
		return err
	}
	if !authorized {
		return errDenied
	}
	g := gameUsage{Game: in.Game, Environment: consoleServicesDeployment(), Realm: in.Environment}
	if exactServiceLanesOnPrimary() {
		if err := loadScopedRuntimeUsage(ctx, tx, &g, start, now); err != nil {
			return err
		}
	} else if servicesRealmScope(g.Realm).Diagnostics == scopeAvailable {
		var ns, cpu float64
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(player_ns),0),coalesce(max(peak),0),
 coalesce(sum(ingress),0),coalesce(sum(egress),0),coalesce(sum(calls),0),coalesce(sum(compute_ns),0)
 FROM service_usage WHERE game=$1 AND month=$2`, g.Game, start.Format("2006-01-02")).
			Scan(&ns, &g.Peak, &g.Ingress, &g.Egress, &g.Calls, &cpu); err != nil {
			return err
		}
		g.Minutes = ns / 6e10
		g.AvgCCU = ns / 1e9 / max(min(now.Sub(start), start.AddDate(0, 1, 0).Sub(start)).Seconds(), 0.001)
		g.ComputeSeconds = cpu / 1e9
	}
	if err := loadScopedServices(ctx, tx, &g, out.Code, uid); err != nil {
		return err
	}
	out.Usage = []gameUsage{g}
	return nil
}
