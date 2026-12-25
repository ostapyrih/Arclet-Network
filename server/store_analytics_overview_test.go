package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"
)

func TestStoreAnalyticsOverview(t *testing.T) {
	dsn := os.Getenv("ARCLET_LISTING_TEST_DSN")
	if dsn == "" {
		t.Skip("set ARCLET_LISTING_TEST_DSN to a disposable migrated PostgreSQL database")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	account := func(nick string) int64 {
		t.Helper()
		var id int64
		if err := tx.QueryRowContext(ctx, "INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", nick).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	owner, other, tester := account("OverviewOwner"), account("OverviewOther"), account("OverviewTester")
	older, excluded := account("OverviewOlder"), account("OverviewExcluded")
	web, empty, device, session := secret(32), secret(32), secret(32), secret(32)
	exec("SET LOCAL TIME ZONE 'America/Los_Angeles'")
	exec("INSERT INTO consoles(device,owner_id) VALUES($1,$2)", digest(device), owner)
	exec("INSERT INTO profile_links(device,slot,account_id) VALUES($1,1,$2)", digest(device), owner)
	exec(`INSERT INTO sessions(digest,account_id,device,slot,expires) VALUES
	 ($1,$2,NULL,NULL,now()+interval '1 hour'),($3,$4,NULL,NULL,now()+interval '1 hour'),
	 ($5,$2,$6,1,now()+interval '1 hour')`, digest(web), owner, digest(empty), tester, digest(session), digest(device))
	exec(`INSERT INTO developer_projects(game,owner_id,title,title_en) VALUES
	 ('ov-b',$1,'Brick',''),('ov-a',$1,'UK','Brick'),('ov-idle',$1,'Idle',''),
	 ('ov-shared',$2,'Private draft',''),('ov-hidden',$2,'Other title','')`, owner, other)
	exec("INSERT INTO game_developers(account_id,game) VALUES ($1,'ov-a'),($1,'ov-shared')", owner)
	exec("INSERT INTO developer_testers(project,account_id) VALUES ('ov-hidden',$1),('ov-a',$2)", owner, tester)
	exec("INSERT INTO staff(account_id,role) VALUES($1,'reviewer')", tester)
	today := time.Now().UTC().Truncate(24 * time.Hour)
	exec(`INSERT INTO store_downloads_daily VALUES ('ov-a',$1::date,3,2),('ov-b',$1::date-6,4,1),
	 ('ov-shared',$1::date,1,1),('ov-b',$1::date-29,8,4),('ov-a',$1::date-30,50,50),
	 ('ov-hidden',$1::date,50,50),('ov-a',$1::date+1,50,50)`, today.Format(time.DateOnly))
	exec(`INSERT INTO console_downloads(game,day,version,installs,updates) VALUES
	 ('ov-a',$1::date,256,5,1),('ov-a',$1::date,512,2,3),('ov-b',$1::date-6,256,2,6),
	 ('ov-b',$1::date-7,256,6,5),('ov-hidden',$1::date,512,50,50),('ov-a',$1::date+1,256,50,50)`, today.Format(time.DateOnly))
	// Launches occur at exactly midnight UTC, not the database session's midnight.
	exec(`INSERT INTO activity(game,player,created) SELECT g,p,$1::timestamptz-i*interval '24 hours'
	 FROM (VALUES ('ov-a',$2::bigint,0),('ov-a',$2,0),('ov-b',$2,0),('ov-b',$2,6),
	  ('ov-b',$3::bigint,6),('ov-a',$3,7),('ov-a',$4::bigint,12),('ov-b',$4,29),
	  ('ov-a',$5::bigint,35),('ov-a',$6::bigint,36),('ov-hidden',$6,0),('ov-b',$6,-1),
	  ('ov-a',NULL,0)) AS v(g,p,i)`, today, owner, other, tester, older, excluded)

	const op = "store-analytics-overview"
	for _, in := range []request{{Period: 7}, {Token: session, Device: device, Slot: 1, Period: 7}} {
		if err := action(ctx, tx, op, in, &result{}); !errors.Is(err, errDenied) {
			t.Fatalf("missing or console credentials: %v", err)
		}
	}
	for _, n := range []int{0, 1, 8, 31} {
		if err := action(ctx, tx, op, request{Token: web, Period: n}, &result{}); !errors.Is(err, errConflict) {
			t.Fatalf("invalid period %d: %v", n, err)
		}
	}
	type playTotals struct {
		Minutes  int `json:"play_minutes"`
		Sessions int `json:"timed_sessions"`
	}
	type game struct {
		playTotals
		Game, Title       string
		Installs, Updates int
		Active            int `json:"active_players"`
	}
	type day struct {
		playTotals
		Date    string
		Web     int `json:"web_installs"`
		Console int `json:"console_installs"`
		Active  int `json:"active_players_7d"`
	}
	type overview struct {
		playTotals
		Installs, Updates int
		Active            int `json:"active_players"`
		Days              []day
		Games             []game
	}
	get := func(token string, period int) overview {
		t.Helper()
		var out result
		if err := action(ctx, tx, op, request{Token: token, Period: period}, &out); err != nil {
			t.Fatal(err)
		}
		var o overview
		dec := json.NewDecoder(bytes.NewReader(out.Overview))
		dec.DisallowUnknownFields() // No player IDs, names, sessions or private project fields.
		if err := dec.Decode(&o); err != nil || len(o.Days) != period || o.Games == nil {
			t.Fatalf("bad overview: %s (%v)", out.Overview, err)
		}
		for i, d := range o.Days {
			if d.Date != today.AddDate(0, 0, i+1-period).Format(time.DateOnly) {
				t.Fatalf("wrong UTC day at %d: %+v", i, d)
			}
		}
		return o
	}
	week := get(web, 7)
	if week.Installs != 17 || week.Updates != 14 || week.Active != 2 || len(week.Games) != 4 ||
		week.Games[0] != (game{playTotals{}, "ov-a", "Brick", 10, 6, 1}) || week.Games[1] != (game{playTotals{}, "ov-b", "Brick", 6, 7, 2}) ||
		week.Games[2] != (game{playTotals{}, "ov-idle", "Idle", 0, 0, 0}) || week.Games[3] != (game{playTotals{}, "ov-shared", "ov-shared", 1, 1, 0}) {
		t.Fatalf("weekly totals, titles or scope: %+v", week)
	}
	if week.Days[0] != (day{playTotals{}, week.Days[0].Date, 4, 2, 3}) || week.Days[1] != (day{playTotals{}, week.Days[1].Date, 0, 0, 2}) ||
		week.Days[6] != (day{playTotals{}, week.Days[6].Date, 4, 7, 2}) {
		t.Fatalf("daily split or rolling deduplication: %+v", week.Days)
	}
	month := get(web, 30)
	if month.Installs != 31 || month.Updates != 23 || month.Active != 3 || month.Days[0].Active != 2 ||
		month.Days[1].Active != 1 || month.Days[29].Active != 2 || month.Games[0].Active != 3 || month.Games[1].Active != 3 {
		t.Fatalf("monthly range or lookback: %+v", month)
	}
	if o := get(empty, 7); len(o.Games) != 0 || o.Installs != 0 || o.Updates != 0 || o.Active != 0 || o.Days[6].Active != 0 {
		t.Fatalf("tester/reviewer saw private metrics: %+v", o)
	}
	exec("DELETE FROM game_developers WHERE account_id=$1", owner)
	if o := get(web, 7); len(o.Games) != 3 || o.Installs != 16 || o.Updates != 13 {
		t.Fatalf("grant revocation affected the wrong games: %+v", o)
	}
}
