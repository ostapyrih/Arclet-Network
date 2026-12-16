package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// Exercise the actual JSON decoder, authentication, commit and ACK path. This
// test makes real commits; only run it against a disposable migrated database.
func TestPlayTimeHomeSync(t *testing.T) {
	dsn := os.Getenv("ARCLET_LISTING_TEST_DSN")
	if dsn == "" {
		t.Skip("set ARCLET_LISTING_TEST_DSN to a disposable migrated PostgreSQL database")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("SET TIME ZONE 'America/Los_Angeles'")
	type object = map[string]any
	handler := identity(db, nil)
	var cookie *http.Cookie
	call := func(op string, payload object, status int) result {
		t.Helper()
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/api/v1/id/"+op, bytes.NewReader(body))
		req.SetPathValue("op", op)
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil && payload["device"] == nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if cookies := w.Result().Cookies(); len(cookies) > 0 {
			cookie = cookies[0]
		}
		var out result
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("%s: want %d, got %d: %s", op, status, w.Code, w.Body.String())
		}
		if status != 200 && (out.PlayAck != "" || out.PlayScope != "") {
			t.Fatal("play state returned on error")
		}
		return out
	}
	device, nick, password, game := secret(32), "P"+secret(6), secret(10), "pt-"+secret(6)
	guest := "G" + secret(6)
	// Only remove this test's own disposable fixtures, including failed runs.
	defer func() {
		for _, query := range []string{
			"DELETE FROM activity WHERE player IN (SELECT id FROM accounts WHERE nick IN ($1,$2))",
			"DELETE FROM developer_projects WHERE owner_id IN (SELECT id FROM accounts WHERE nick IN ($1,$2))",
			"DELETE FROM sessions WHERE account_id IN (SELECT id FROM accounts WHERE nick IN ($1,$2))",
			"DELETE FROM profile_links WHERE account_id IN (SELECT id FROM accounts WHERE nick IN ($1,$2))",
			"DELETE FROM consoles WHERE owner_id IN (SELECT id FROM accounts WHERE nick IN ($1,$2))",
			"DELETE FROM accounts WHERE nick IN ($1,$2)",
		} {
			if _, err := db.Exec(query, nick, guest); err != nil {
				t.Error(err)
			}
		}
	}()
	login := object{"nick": nick, "password": password, "device": device, "slot": 0}
	token := call("register", login, 200).Token
	call("login", object{"nick": nick, "password": password}, 200)
	if cookie == nil {
		t.Fatal("no web session")
	}
	exec("INSERT INTO developer_projects(owner_id,game,title) SELECT id,$1,'Clock' FROM accounts WHERE nick=$2", game, nick)
	home := object{"device": device, "slot": 0, "token": token, "action": "home", "games": object{}}
	scope := call("sync", home, 200).PlayScope
	if !playID.MatchString(scope) {
		t.Fatalf("missing scope: %q", scope)
	}
	report := object{"game": game, "version": 256, "session": secret(16), "scope": scope, "minutes": 0}
	home["play"] = report
	check := func(in object, expected any) result {
		t.Helper()
		out := call("sync", in, 200)
		if out.PlayAck != expected {
			t.Fatalf("wrong ack: got %q want %q", out.PlayAck, expected)
		}
		return out
	}
	count := func(want int) {
		t.Helper()
		var got int
		if err := db.QueryRow("SELECT count(*) FROM play_sessions WHERE game=$1", game).Scan(&got); err != nil || got != want {
			t.Fatalf("want %d sessions; got %d: %v", want, got, err)
		}
	}
	for _, bad := range []object{
		{"minutes": -1}, {"minutes": 65536}, {"minutes": nil}, {"version": nil}, {"version": -1}, {"version": 1 << 24},
		{"session": strings.Repeat("Z", 32)}, {"session": "abcd"}, {"scope": secret(16)}, {"game": "../bad"},
	} {
		r := maps.Clone(report)
		maps.Copy(r, bad)
		req := maps.Clone(home)
		req["play"] = r
		if check(req, "").PlayScope != scope {
			t.Fatal("bad report blocked scope refresh")
		}
	}
	for _, bad := range []object{{"minutes": 1.5}, {"minutes": "5"}, {"junk": true}} {
		r := maps.Clone(report)
		maps.Copy(r, bad)
		req := maps.Clone(home)
		req["play"] = r
		call("sync", req, 400)
	}
	for _, bad := range []object{{"device": secret(32)}, {"slot": 2}, {"job": 42, "outcome": "bad"}} {
		req := maps.Clone(home)
		maps.Copy(req, bad)
		call("sync", req, 401)
	}
	bg := maps.Clone(home)
	bg["action"] = ""
	if check(bg, "").PlayScope != "" {
		t.Fatal("scope on background sync")
	}
	count(0) // failed job validation after insert must roll back, not ACK
	check(home, report["session"])
	check(home, report["session"])
	count(1)
	var day string
	if err := db.QueryRow("SELECT to_char(day,'YYYY-MM-DD') FROM play_sessions WHERE game=$1", game).Scan(&day); err != nil || day != time.Now().UTC().Format(time.DateOnly) {
		t.Fatal("not UTC", day, err)
	}
	exec("UPDATE play_sessions SET day=day-7 WHERE game=$1", game)
	for _, n := range []int{2880, 2880, 42} {
		report["minutes"] = n
		check(home, report["session"])
	}
	report["game"] = game + "b"
	check(home, "")
	report["game"] = game
	report["version"] = 0
	check(home, "")
	report["session"] = secret(16)
	report["minutes"] = 0
	check(home, report["session"])
	count(2)

	// Session token renewal must preserve the link, not any old credentials.
	home["token"] = call("login", login, 200).Token
	if check(home, report["session"]).PlayScope != scope {
		t.Fatal("renewal changed scope")
	}
	call("sync", object{"device": device, "token": token, "action": "home", "games": object{}}, 401)
	other := maps.Clone(home)
	other["slot"] = 1
	other["token"] = call("register", object{"device": device, "slot": 1, "nick": guest, "password": password}, 200).Token
	otherScope := check(other, "").PlayScope
	if !playID.MatchString(otherScope) || otherScope == scope {
		t.Fatal("shared scope across accounts")
	}
	social := func(action, text string) result {
		t.Helper()
		return call("social", object{"device": device, "slot": 0, "token": home["token"], "action": action, "text": text, "version": 256, "play": report}, 200)
	}
	launch := social("play", game)
	if launch.Next <= 0 || launch.PlayScope != scope || launch.PlayAck != "" {
		t.Fatal("bad online launch")
	}
	call("social", object{"device": device, "token": home["token"], "action": "playEnd", "job": launch.Next, "cursor": 120}, 200)
	firstShort := report["session"]
	report["session"] = secret(16)
	if social("status", "away").PlayScope != scope || social("status", "invisible").PlayScope != "off" || check(home, "").PlayScope != "off" || social("play", game).Next != 0 {
		t.Fatal("bad presence opt-out")
	}
	for _, status := range []string{"offline", "online"} {
		out := call("social", object{"action": "status", "text": status}, 200)
		if out.PlayScope != "" {
			t.Fatal("web received console scope")
		}
		if status == "offline" && check(home, "").PlayScope != "off" {
			t.Fatal("offline reporting")
		}
	}
	fresh := check(home, "").PlayScope
	if !playID.MatchString(fresh) || fresh == scope || check(other, "").PlayScope != otherScope {
		t.Fatal("wrong privacy scope rotation")
	}
	report["scope"] = fresh
	call("detach", object{"device": device, "token": home["token"], "slot": 0, "nick": guest}, 200)
	home["token"] = call("login", login, 200).Token
	relink := check(home, "").PlayScope
	if !playID.MatchString(relink) || relink == fresh {
		t.Fatal("stale link after re-pair")
	}
	report["scope"] = relink
	report["session"] = firstShort
	check(home, "") // Old sessions cannot be re-tagged into the current scope.
	count(2)

	// No launch or legacy seconds backfill. The zero-minute offline-only
	// version counts as one session; the 48 h replay stays seven days ago.
	type totals struct {
		Minutes  int `json:"play_minutes"`
		Sessions int `json:"timed_sessions"`
	}
	for _, n := range []int{7, 30} {
		raw := call("store-analytics-overview", object{"period": n}, 200).Overview
		var o struct {
			totals
			Days, Games []totals
			Active      int `json:"active_players"`
		}
		want := totals{0, 1}
		if n == 30 {
			want = totals{2880, 2}
		}
		if json.Unmarshal(raw, &o) != nil || o.totals != want || len(o.Games) != 1 || o.Games[0] != want || len(o.Days) != n || o.Days[n-1] != (totals{0, 1}) || o.Active != 1 || (n == 30 && o.Days[22] != (totals{2880, 1})) {
			t.Fatalf("overview: %s", raw)
		}
	}
	metrics := call("store-analytics", object{"game": game}, 200).StoreAnalytics
	if len(metrics) != 1 || metrics[0].PlayMinutes != 2880 || metrics[0].TimedSessions != 2 {
		t.Fatal("wrong project totals", metrics)
	}
	var versions []struct {
		totals
		Version, Plays, Completed int
	}
	var days []totals
	g := metrics[0]
	if json.Unmarshal(g.Versions, &versions) != nil || len(versions) != 2 || versions[0].Version != 256 || versions[0].totals != (totals{2880, 1}) || versions[0].Plays != 1 || versions[0].Completed != 1 || versions[1].Version != 0 || versions[1].Plays != 0 || versions[1].totals != (totals{0, 1}) {
		t.Fatalf("versions: %s", g.Versions)
	}
	if json.Unmarshal(g.Days, &days) != nil || len(days) != 30 || days[22] != (totals{2880, 1}) || days[29] != (totals{0, 1}) {
		t.Fatalf("days: %s", g.Days)
	}
}

func TestPlayReportBounds(t *testing.T) {
	var p playReport
	p.Game, p.Scope, p.Session = "max", secret(16), secret(16)
	v, m := 0xffffff, 65535
	p.Version, p.Minutes = &v, &m
	if !p.valid() {
		t.Fatal("valid unsigned maxima rejected")
	}
	p.Minutes = nil
	if p.valid() {
		t.Fatal("missing minutes accepted")
	}
	p.Minutes, p.Version = &m, nil
	if p.valid() {
		t.Fatal("missing version accepted")
	}
}
