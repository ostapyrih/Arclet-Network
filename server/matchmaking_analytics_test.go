package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestQueueWindowBoundaries(t *testing.T) {
	at := time.Date(2026, 12, 19, 1, 13, 55, 0, time.FixedZone("CET", 3600))
	for _, tc := range []struct {
		key, period, first string
		step               time.Duration
		length             int
	}{
		{"24h", "hour", "2026-12-18T01:00:00Z", time.Hour, 24},
		{"7d", "day", "2026-12-13T00:00:00Z", 24 * time.Hour, 7},
	} {
		first, step, n, period := queueWindow(at, tc.key)
		if first.Format(time.RFC3339) != tc.first || step != tc.step || n != tc.length || period != tc.period {
			t.Fatalf("%s: %v, %v, %d, %s", tc.key, first, step, n, period)
		}
	}
}

// An actual hub, HTTP owner route, and disposable PostgreSQL supplied by the
// existing TestPrivateServiceFlow harness; no real user, Store, or remote DB.
func verifyQueueAnalytics(t *testing.T, db *sql.DB) {
	t.Helper()
	t.Setenv("ARCLET_ENV", "production")
	exec := func(q string, args ...any) {
		t.Helper()
		if _, e := db.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec(`INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES ('GardenThird','a','b','c');
 INSERT INTO session_policy(game,version,capacity,wasm,relay,player_create,can_save)
 SELECT 'garden',v,CASE WHEN v IN (370,375) THEN 2 ELSE 4 END,false,true,false,false FROM generate_series(370,375) AS v;
 INSERT INTO developer_projects(game,owner_id,title) VALUES('other-garden',2,'Other');
 INSERT INTO session_policy VALUES('other-garden',370,2,false,true,false,false)`)
	owner, other := secret(32), secret(32)
	exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,1,now()+interval '1 hour'),($2,2,now()+interval '1 hour')", digest(owner), digest(other))

	h, err := beginHub(db, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer h.shutdown()
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/developer/matchmaking/{game}/analytics", queueAnalyticsHTTP(db))
	mux.Handle("POST /api/v1/developer/matchmaking/{game}", queueSettings(db))
	mux.Handle("POST /api/v1/id/{op}", identity(db, h))
	do := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	configure := func(v int, enabled bool) {
		t.Helper()
		resp := do(http.MethodPost, "/api/v1/developer/matchmaking/garden", owner, fmt.Sprintf(`{"version":%d,"enabled":%t}`, v, enabled))
		if resp.Code != 204 {
			t.Fatalf("queue config: %d %s", resp.Code, resp.Body)
		}
	}
	const route = "/api/v1/developer/matchmaking/garden/analytics"
	metrics := func(v int, win string) queueAnalytics {
		t.Helper()
		resp := do(http.MethodGet, fmt.Sprintf("%s?version=%d&window=%s", route, v, win), owner, "")
		out := queueAnalytics{}
		if resp.Code != 200 || resp.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(resp.Body.Bytes(), &out) != nil {
			t.Fatalf("analytics: %d %s", resp.Code, resp.Body)
		}
		want := 24
		if win == "7d" {
			want = 7
		}
		if out.Window != win || len(out.Buckets) != want {
			t.Fatalf("invalid bucket series %+v", out)
		}
		var m, c, e int64
		for i, b := range out.Buckets {
			if b.Start.Location() != time.UTC || i > 0 && !b.Start.After(out.Buckets[i-1].Start) {
				t.Fatal("expected ascending UTC buckets")
			}
			m, c, e = m+b.Matched, c+b.Cancelled, e+b.Expired
		}
		if m != out.Matched || c != out.Cancelled || e != out.Expired {
			t.Fatal("summary differs from bucket totals")
		}
		return out
	}
	for _, tc := range []struct {
		url, token string
		status     int
	}{
		{route + "?version=370&window=24h", "", 401},
		{route + "?version=370&window=24h", other, 404},
		{"/api/v1/developer/matchmaking/other-garden/analytics?version=370&window=24h", owner, 404},
		{route + "?version=999&window=24h", owner, 404},
		{route + "?version=370&window=all", owner, 400},
		{route + "?version=370&version=371&window=24h", owner, 400},
		{route + "?version=-10&window=24h", owner, 400},
	} {
		if got := do(http.MethodGet, tc.url, tc.token, "").Code; got != tc.status {
			t.Fatalf("%s: HTTP %d want %d", tc.url, got, tc.status)
		}
	}
	if empty := metrics(374, "24h"); empty.CoverageStart != nil || empty.P90WaitMS != nil || empty.Matched+empty.Cancelled+empty.Expired != 0 {
		t.Fatalf("unconfigured build got fabricated coverage: %+v", empty)
	}
	for _, v := range []int{370, 371, 372, 373, 375} {
		configure(v, true)
	}
	if empty := metrics(370, "7d"); empty.CoverageStart == nil || empty.P90WaitMS != nil || empty.Matched+empty.Cancelled+empty.Expired != 0 {
		t.Fatalf("new build should have partial coverage but no outcomes: %+v", empty)
	}
	actor := func(uid int64, version int) request {
		t.Helper()
		device := secret(32)
		tx, e := db.Begin()
		if e != nil {
			t.Fatal(e)
		}
		defer tx.Rollback()
		var res result
		if e = issue(t.Context(), tx, request{Device: device}, uid, &res); e != nil {
			t.Fatal(e)
		}
		if e = tx.Commit(); e != nil {
			t.Fatal(e)
		}
		return request{Device: device, Token: res.Token, Game: "garden", Version: &version}
	}
	call := func(who request, action, ticket string, want int) result {
		t.Helper()
		who.Action, who.Code = action, ticket
		wire, _ := json.Marshal(who)
		resp := do(http.MethodPost, "/api/v1/id/lobby", "", string(wire))
		var state result
		if resp.Code != want || (want == 200 && json.Unmarshal(resp.Body.Bytes(), &state) != nil) {
			t.Errorf("%s: %d expected %d; %s", action, resp.Code, want, resp.Body)
		}
		return state
	}
	wait := func(who request) string {
		t.Helper()
		res := call(who, "queueJoin", "", 200)
		if res.Queue == nil || res.Queue.State != "waiting" || res.Queue.Ticket == "" {
			t.Fatalf("expected waiting, got %+v", res.Queue)
		}
		return res.Queue.Ticket
	}

	// Reservation is counted once per search, not per roster or acknowledgement.
	a, b := actor(1, 370), actor(2, 370)
	ticketA := wait(a)
	exec(`UPDATE matchmaking_tickets SET entered_at=now()-interval '2 seconds' WHERE ticket=$1`, ticketA)
	call(a, "queuePoll", ticketA, 200)
	r := call(b, "queueJoin", "", 200)
	if r.Queue == nil || r.Queue.State != "assigned" {
		t.Fatalf("expected reservation, got %+v", r.Queue)
	}
	call(a, "queuePoll", ticketA, 200)
	call(b, "queueJoin", "", 200)
	call(a, "queueCancel", ticketA, 200)
	if out := metrics(370, "24h"); out.Matched != 2 || out.Cancelled != 0 || out.Expired != 0 || out.P90WaitMS == nil || *out.P90WaitMS < 1900 {
		t.Fatalf("retry, poll or assigned cancel changed outcome: %+v", out)
	}

	// Double cancel racing a poll emits just one observation; a wrong ticket
	// can't consume the search, and reauthentication can supersede an old one.
	c, d := actor(3, 371), actor(2, 371)
	ct := wait(c)
	call(c, "queueCancel", secret(32), 200)
	var race sync.WaitGroup
	for _, action := range []string{"queuePoll", "queueCancel", "queueCancel"} {
		race.Go(func() { call(c, action, ct, 200) })
	}
	race.Wait()
	dt := wait(d)
	exec("DELETE FROM sessions WHERE digest=$1", digest(d.Token))
	replacement := actor(2, 371)
	nt := wait(replacement)
	if nt == dt {
		t.Fatal("reauthenticated player inherited old ticket")
	}
	if out := metrics(371, "24h"); out.Cancelled != 1 || out.Expired != 0 {
		t.Fatalf("wrong ticket/retries/replacement changed outcome: %+v", out)
	}

	// Owner toggles keep live tickets intact but don't count their shutdown as
	// abandonment. A ticket that already timed out before the toggle is still
	// an expiry, even if the worker has not removed it yet.
	old := wait(c)
	configure(371, false)
	configure(371, true)
	call(c, "queueCancel", old, 200)
	exec(`UPDATE matchmaking_tickets SET seen_at=now()-interval '50 seconds'
 WHERE ticket=$1`, nt)
	// nt was intentionally interrupted by the first toggle.
	expiring := wait(c)
	exec(`UPDATE matchmaking_tickets SET seen_at=now()-interval '50 seconds' WHERE ticket=$1`, expiring)
	configure(371, false)
	if read := metrics(371, "24h"); read.Expired != 0 {
		t.Fatalf("GET finalized a ticket: %+v", read)
	}
	if err = maintainMatchmaking(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if out := metrics(371, "7d"); out.Expired != 1 || out.Cancelled != 1 || out.P90WaitMS != nil {
		t.Fatalf("owner toggle or idle TTL miscount: %+v", out)
	}

	// An expired ticket racing explicit cancellation can contribute only the
	// TTL outcome. The same lock is held by the real idle sweep and the route.
	configure(374, true)
	expiredActor := actor(3, 374)
	expiredTicket := wait(expiredActor)
	exec("UPDATE matchmaking_tickets SET seen_at=now()-interval '51 seconds' WHERE ticket=$1", expiredTicket)
	var expireRace sync.WaitGroup
	expireRace.Go(func() {
		if e := maintainMatchmaking(t.Context(), db); e != nil {
			t.Error(e)
		}
	})
	expireRace.Go(func() { call(expiredActor, "queueCancel", expiredTicket, 200) })
	expireRace.Wait()
	if out := metrics(374, "24h"); out.Expired != 1 || out.Cancelled != 0 {
		t.Fatalf("expiry and cancellation double-counted: %+v", out)
	}

	// Untracked historic waiting, assigned and expired auth records exercise
	// the ordinary idle maintenance goroutine, not an analytics fetch.
	e := actor(2, 372)
	late := wait(e)
	exec(`DELETE FROM sessions WHERE digest=$1`, digest(e.Token))
	exec(`UPDATE matchmaking_tickets SET entered_at=now()-interval '11 minutes' WHERE ticket=$1`, late)
	exec(`INSERT INTO matchmaking_tickets(game,version,player,ticket,session_hash,entered_at,seen_at,room)
 VALUES('garden',372,1,'legacy-ticket',$1,now()-interval '1 hour',now()-interval '1 hour',NULL),
       ('garden',372,3,'old-assigned-ticket',$1,now()-interval '25 hours',now()-interval '25 hours','old-room')`, digest(owner))
	if out := metrics(372, "24h"); out.Expired != 0 {
		t.Fatal("read-only API processed idle tickets")
	}
	deadline := time.Now().Add(13 * time.Second)
	for {
		var n int
		if err = db.QueryRow("SELECT count(*) FROM matchmaking_tickets WHERE game='garden' AND version=372").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("hub maintenance does not clean idle queues")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if out := metrics(372, "24h"); out.Expired != 1 || out.Cancelled != 0 || out.Matched != 0 {
		t.Fatalf("historical, assigned, or dead-auth accounting wrong: %+v", out)
	}

	// Both buckets and the weighted rank are derived from counted events. The
	// following are synthetic regression bins, never used for production backfill.
	exec(`UPDATE matchmaking_queues SET analytics_since=now()-interval '3 days' WHERE game='garden' AND version=373;
 INSERT INTO matchmaking_outcomes VALUES
 ('garden',373,date_trunc('hour',now(),'UTC'),'matched',100,8),
 ('garden',373,date_trunc('hour',now(),'UTC'),'matched',250,1),
 ('garden',373,date_trunc('hour',now(),'UTC'),'matched',390,1),
 ('garden',373,date_trunc('hour',now(),'UTC')-interval '2 days','expired',-1,4),
 ('garden',373,date_trunc('hour',now(),'UTC')-interval '9 days','matched',20,1);
 INSERT INTO matchmaking_queues(game,version,transport,seats,enabled,analytics_since)
 VALUES('other-garden',370,'relay',2,true,now());
 INSERT INTO matchmaking_outcomes VALUES
 ('other-garden',370,date_trunc('hour',now(),'UTC'),'matched',200,100)`)
	if out := metrics(373, "24h"); out.P90WaitMS == nil || *out.P90WaitMS != 250 || out.Matched != 10 || out.Expired != 0 || out.Buckets[23].Matched != 10 {
		t.Fatalf("wrong exact weighted P90 or hourly window: %+v", out)
	}
	if out := metrics(373, "7d"); out.P90WaitMS == nil || *out.P90WaitMS != 250 || out.Matched != 10 || out.Expired != 4 || out.Buckets[4].Expired != 4 {
		t.Fatalf("wrong daily window: %+v", out)
	}
	if out := metrics(370, "7d"); out.Matched != 2 {
		t.Fatal("other game with same packed version leaked")
	}
	if err = maintainMatchmaking(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var off bool
	if err = db.QueryRow(`SELECT EXISTS(SELECT FROM matchmaking_outcomes
 WHERE bucket < date_trunc('hour',now(),'UTC')-interval '192 hours')`).Scan(&off); err != nil || off {
		t.Fatalf("retention did not remove out-of-range bins: %t %v", off, err)
	}

	// Rejecting a histogram transaction must roll back assignment as well.
	// Retrying that search on the next request commits exactly one outcome.
	p, q := actor(1, 375), actor(2, 375)
	first := wait(p)
	exec(`CREATE FUNCTION refuse_fixture_outcome() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
  IF NEW.version=375 THEN RAISE EXCEPTION 'fixture rollback'; END IF;
  RETURN NEW;
 END; $$;
 CREATE TRIGGER reject_fixture_outcome BEFORE INSERT ON matchmaking_outcomes
 FOR EACH ROW EXECUTE FUNCTION refuse_fixture_outcome()`)
	resp := q
	resp.Action = "queueJoin"
	wire, _ := json.Marshal(resp)
	if failed := do(http.MethodPost, "/api/v1/id/lobby", "", string(wire)); failed.Code < 400 {
		t.Fatalf("rollback incorrectly replied assigned: %d %s", failed.Code, failed.Body)
	}
	var visible int
	if err = db.QueryRow("SELECT count(*) FROM matchmaking_tickets WHERE version=375 AND ticket=$1 AND room IS NULL", first).Scan(&visible); err != nil || visible != 1 || metrics(375, "24h").Matched != 0 {
		t.Fatalf("commit and analytics not atomic: %d %v", visible, err)
	}
	exec("DROP TRIGGER reject_fixture_outcome ON matchmaking_outcomes; DROP FUNCTION refuse_fixture_outcome()")
	call(q, "queueJoin", "", 200)
	if out := metrics(375, "24h"); out.Matched != 2 {
		t.Fatalf("retry after rollback did not commit once: %+v", out)
	}

	// Aggregate storage and JSON shapes have no player/ticket/room or raw key.
	var columns string
	err = db.QueryRow(`SELECT string_agg(column_name,',' ORDER BY ordinal_position) FROM information_schema.columns
 WHERE table_schema='public' AND table_name='matchmaking_outcomes'`).Scan(&columns)
	got := do(http.MethodGet, route+"?version=370&window=24h", owner, "")
	if err != nil || columns != "game,version,bucket,outcome,wait_ms,searches" || bytes.Contains(got.Body.Bytes(), []byte(ticketA)) ||
		strings.Contains(got.Body.String(), "room") || strings.Contains(got.Body.String(), "player") {
		t.Fatalf("private telemetry shape: %q, err=%v, %s", columns, err, got.Body)
	}
}
