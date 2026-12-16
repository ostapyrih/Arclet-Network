package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestPrivateProfileActivityHTTP(t *testing.T) {
	dsn := os.Getenv("ARCLET_LISTING_TEST_DSN")
	if dsn == "" {
		t.Skip("set ARCLET_LISTING_TEST_DSN to a disposable migrated PostgreSQL database")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Session fixtures must be visible to the real handler, which opens its
	// own transaction. Unique names prevent overlaps on repeated test runs.
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	account := func() int64 {
		t.Helper()
		var id int64
		if err := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", "PA"+secret(7)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	self, peer := account(), account()
	device := secret(32)
	t.Cleanup(func() {
		// Transactions in the test have finished; delete only its fixtures.
		cleanup, err := sql.Open("postgres", dsn)
		if err != nil {
			t.Error(err)
			return
		}
		defer cleanup.Close()
		for _, q := range []string{
			"DELETE FROM sessions WHERE account_id IN ($1,$2)",
			"DELETE FROM profile_links WHERE account_id IN ($1,$2)",
			"DELETE FROM consoles WHERE owner_id IN ($1,$2)",
			"DELETE FROM achievements WHERE account_id IN ($1,$2)",
			"DELETE FROM activity WHERE player IN ($1,$2)",
			"DELETE FROM play_sessions WHERE player IN ($1,$2)",
			"DELETE FROM accounts WHERE id IN ($1,$2)",
		} {
			if _, err := cleanup.Exec(q, self, peer); err != nil {
				t.Error(err)
			}
		}
	})
	selfToken, peerToken, deviceToken, expiredToken := secret(32), secret(32), secret(32), secret(32)
	exec("INSERT INTO consoles(device,owner_id) VALUES ($1,$2)", digest(device), self)
	exec("INSERT INTO profile_links(device,slot,account_id) VALUES ($1,0,$2)", digest(device), self)
	exec(`INSERT INTO sessions(digest,account_id,device,slot,expires) VALUES
	 ($1,$2,NULL,NULL,now()+interval '1 hour'),($3,$4,NULL,NULL,now()+interval '1 hour'),
	 ($5,$2,$6,0,now()+interval '1 hour'),($7,$2,NULL,NULL,now()-interval '1 hour')`,
		digest(selfToken), self, digest(peerToken), peer, digest(deviceToken), digest(device), digest(expiredToken))
	exec(`INSERT INTO activity(player,game,title,created,seconds) VALUES
	 ($1,'brick','Old Name','2026-07-14 08:00:00-03',99999),
	 ($1,'zero','Zero','2026-07-29 12:00:00+05',99999),
	 ($1,'brick','Brick','2026-07-31 13:15:00+05',20),
	 ($1,'old-client','','2026-07-25 16:00:00+02',7200),
	 ($2,'brick','Someone else’s Brick','2026-07-31 18:00:00+00',120),
	 ($2,'other-private-game','Other private game','2026-07-31 18:00:00+00',120)`, self, peer)
	reg := func(uid int64, game string, minutes int) {
		t.Helper()
		exec(`INSERT INTO play_sessions(player,session_hash,scope_hash,game,version,minutes,day)
		 VALUES($1,$2,$3,$4,1,$5,'2026-08-01')`, uid, digest(secret(32)), digest(secret(32)), game, minutes)
	}
	reg(self, "brick", 2)
	reg(self, "brick", 9)
	reg(self, "zero", 0)
	reg(self, "offline-only", 5)
	reg(peer, "brick", 500)
	for i := 1; i <= 8; i++ {
		exec("INSERT INTO achievements(account_id,game,code,title,goal,progress) VALUES($1,'brick',$2,$3,1,1)",
			self, fmt.Sprintf("badge%d", i), fmt.Sprintf("Badge %d", i))
	}
	exec(`INSERT INTO achievements(account_id,game,code,title,goal,progress) VALUES
	 ($1,'brick','partial','Partial',10,1),($1,'awards-only','only','Only',1,1),
	 ($1,'zero','progress','Progress',3,2),($2,'brick','other','Other private badge',1,1)`, self, peer)

	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identity(db, nil))
	call := func(op, token, body, site string, code int) []byte {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/id/"+op, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", site)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != code || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("want %d and no-store, got %d: %s", code, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	const op = "profile-activity"
	call(op, "", "{}", "same-origin", 401)
	call(op, expiredToken, "{}", "same-origin", 401)
	call(op, selfToken, "{}", "cross-site", 403)
	call(op, "", fmt.Sprintf(`{"token":%q,"device":%q,"slot":0}`, deviceToken, device), "same-origin", 401)
	call(op, "", fmt.Sprintf(`{"token":%q}`, selfToken), "same-origin", 401)
	call(op, peerToken, `{"account_id":123}`, "same-origin", 400)
	body := call(op, selfToken, "{}", "same-origin", 200)
	if bytes.Contains(body, []byte("private")) || bytes.Contains(body, []byte("achievement_count")) {
		t.Fatalf("leaked another account or inferred total: %s", body)
	}
	var out struct {
		HasOlderAchievements bool `json:"has_older_achievements"`
		Recent               []struct {
			Game         string
			Title        string
			LastPlayed   *string `json:"last_played"`
			PlayMinutes  *int    `json:"play_minutes"`
			Unlocked     *int    `json:"unlocked_count"`
			Achievements []struct {
				Code, Title    string
				Goal, Progress int
			}
		}
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Recent) != 5 || !out.HasOlderAchievements {
		t.Fatalf("unexpected recent profile collection: %s (%v)", body, err)
	}
	brick, zero, legacy, offline, awards := out.Recent[0], out.Recent[1], out.Recent[2], out.Recent[3], out.Recent[4]
	if brick.Game != "brick" || brick.Title != "Brick" || brick.LastPlayed == nil || *brick.LastPlayed != "2026-07-31T08:15:00Z" ||
		brick.PlayMinutes == nil || *brick.PlayMinutes != 11 || brick.Unlocked == nil || *brick.Unlocked != 8 || len(brick.Achievements) != 6 ||
		brick.Achievements[0].Code != "badge8" || brick.Achievements[5].Code != "badge3" || brick.Achievements[0].Goal != 1 || brick.Achievements[0].Progress != 1 {
		t.Fatalf("wrong title/date/minutes/badges: %s", body)
	}
	if zero.Game != "zero" || zero.PlayMinutes == nil || *zero.PlayMinutes != 0 ||
		zero.Unlocked == nil || *zero.Unlocked != 0 || zero.Achievements == nil || len(zero.Achievements) != 0 ||
		legacy.Game != "old-client" || legacy.PlayMinutes != nil || legacy.Unlocked != nil ||
		offline.Game != "offline-only" || offline.LastPlayed != nil || offline.PlayMinutes == nil || *offline.PlayMinutes != 5 ||
		awards.Game != "awards-only" || awards.LastPlayed != nil || awards.PlayMinutes != nil ||
		awards.Unlocked == nil || *awards.Unlocked != 1 {
		t.Fatalf("wrong null, zero, or undated data: %s", body)
	}
	peerBody := call(op, peerToken, "{}", "same-origin", 200)
	if bytes.Contains(peerBody, []byte("offline-only")) || bytes.Contains(peerBody, []byte("has_older_achievements")) || !bytes.Contains(peerBody, []byte(`"play_minutes":500`)) {
		t.Fatalf("wrong account scope: %s", peerBody)
	}
	// Taking a private snapshot does not heartbeat/update the account's presence.
	var untouched bool
	if err := db.QueryRow("SELECT active_at IS NULL FROM accounts WHERE id=$1", self).Scan(&untouched); err != nil || !untouched {
		t.Fatalf("profile reads touched account presence: %v", err)
	}
	legacyBody := call("social", selfToken, `{"action":"activity"}`, "same-origin", 200)
	if bytes.Contains(legacyBody, []byte("play_minutes")) || !bytes.Contains(legacyBody, []byte("Old Name")) {
		t.Fatalf("legacy activity feed behavior changed: %s", legacyBody)
	}
	// Simulate records that existed before migration as well as newer reports.
	exec("UPDATE play_sessions SET profile_revision=NULL WHERE player=$1 AND game='offline-only'", self)
	var nick string
	if err := db.QueryRow("SELECT nick FROM accounts WHERE id=$1", self).Scan(&nick); err != nil {
		t.Fatal(err)
	}
	const apply = "SELECT profile_apply_history_baseline($1,$2,$3,$4)"
	if _, err := db.Exec(apply, self, strings.ToLower(nick), "awards-only", "only"); err == nil {
		t.Fatal("wrong exact account nickname was accepted")
	}
	if _, err := db.Exec(apply, self, nick, "awards-only", "wrong"); err == nil {
		t.Fatal("wrong exact achievement code was accepted")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM profile_history_baselines WHERE account_id=$1", self).Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed reset left partial metadata: %v count=%d", err, count)
	}
	exec(apply, self, nick, "awards-only", "only")
	masked := call(op, selfToken, "{}", "same-origin", 200)
	if bytes.Contains(masked, []byte("awards-only")) || bytes.Contains(masked, []byte("old-client")) ||
		bytes.Contains(masked, []byte("offline-only")) || bytes.Contains(masked, []byte("2026-07")) ||
		bytes.Contains(masked, []byte(`"play_minutes":11`)) || !bytes.Contains(masked, []byte("badge8")) {
		t.Fatalf("unexpected profile baseline result %s", masked)
	}
	older := call("social", selfToken, `{"action":"awards"}`, "same-origin", 200)
	if bytes.Contains(older, []byte("awards-only")) || !bytes.Contains(older, []byte("Badge 1")) {
		t.Fatalf("browser achievement history didn't respect exact mask: %s", older)
	}
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var resultForConsole result
	// A duplicate fully-unlocked report neither creates progress nor changes the revision.
	err = syncAwards(ctx, tx, self, request{Award: &award{Game: "awards-only", Code: "only", Title: "Only", Goal: 1, Progress: 1}}, &resultForConsole)
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = listAwards(ctx, tx, self, 0, false, &resultForConsole); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	raw, err := json.Marshal(resultForConsole.Items)
	if err != nil || !bytes.Contains(raw, []byte("awards-only")) {
		tx.Rollback()
		t.Fatalf("console award lost: %s %v", raw, err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	exec("UPDATE play_sessions SET minutes=42 WHERE player=$1 AND game='offline-only'", self)
	exec("INSERT INTO activity(player,game,title,created) VALUES($1,'brick','Fresh launch','2026-08-02T03:04:05Z')", self)
	reg(self, "brick", 3)
	exec("INSERT INTO achievements(account_id,game,code,title,goal,progress) VALUES($1,'awards-only','new_real','New earned award',1,1)", self)
	after := call(op, selfToken, "{}", "same-origin", 200)
	if !bytes.Contains(after, []byte("Fresh launch")) || !bytes.Contains(after, []byte(`"play_minutes":3`)) ||
		!bytes.Contains(after, []byte("new_real")) || bytes.Contains(after, []byte(`"code":"only"`)) ||
		bytes.Contains(after, []byte("offline-only")) {
		t.Fatalf("stale rows resurfaced or new reports were lost: %s", after)
	}
	if afterPeer := call(op, peerToken, "{}", "same-origin", 200); !bytes.Equal(afterPeer, peerBody) {
		t.Fatalf("other account changed after baseline: %s", afterPeer)
	}
	var total int
	if err := db.QueryRow("SELECT sum(minutes) FROM play_sessions WHERE player=$1 AND game='brick'", self).Scan(&total); err != nil || total != 14 {
		t.Fatalf("original session minutes were modified: total=%v err=%v", total, err)
	}
	exec("DELETE FROM profile_history_baselines WHERE account_id=$1", self)
	restored := call(op, selfToken, "{}", "same-origin", 200)
	if !bytes.Contains(restored, []byte(`"play_minutes":14`)) || !bytes.Contains(restored, []byte(`"code":"only"`)) || !bytes.Contains(restored, []byte("offline-only")) {
		t.Fatalf("reversal failed: %s", restored)
	}

	// Incomplete awards can surface again only through a real revision advance.
	exec(apply, self, nick, "brick", "partial")
	older = call("social", selfToken, `{"action":"awards"}`, "same-origin", 200)
	if bytes.Contains(older, []byte("Partial")) {
		t.Fatalf("in-progress mask failed: %s", older)
	}
	tx, err = db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = syncAwards(ctx, tx, self, request{Award: &award{Game: "brick", Code: "partial", Title: "Partial", Goal: 10, Progress: 10}}, &resultForConsole)
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	completed := call(op, selfToken, "{}", "same-origin", 200)
	if !bytes.Contains(completed, []byte(`"code":"partial"`)) {
		t.Fatalf("new achievement revision was hidden: %s", completed)
	}

}
