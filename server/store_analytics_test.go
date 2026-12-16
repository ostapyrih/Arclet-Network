package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestStoreAnalyticsDailySeries(t *testing.T) {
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
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, statement, args...); err != nil {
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
	owner, other, older := account("AnalyticsOwner"), account("AnalyticsOther"), account("AnalyticsOld")
	game := "analytics-test"
	exec("INSERT INTO developer_projects(game,owner_id,title) VALUES($1,$2,'test')", game, owner)
	today := time.Now().UTC().Truncate(24 * time.Hour)
	exec("INSERT INTO store_downloads_daily VALUES ($1,$2::date,3,2)", game, today.Format("2006-01-02"))
	exec("INSERT INTO console_downloads(game,day,version,installs,updates) VALUES ($1,$2::date,256,7,5),($1,$2::date,512,4,0)", game, today.Format("2006-01-02"))
	exec(`INSERT INTO activity(game,player,created,version) VALUES
	 ($1,$2,$5::timestamptz-interval '2 days',256),($1,$2,$5::timestamptz-interval '1 day',512),
	 ($1,$2,$5::timestamptz,768),($1,$2,$5::timestamptz,1024),
	 ($1,$3,$5::timestamptz-interval '6 days',NULL),($1,$4,$5::timestamptz-interval '7 days',512),
	 ($1,$4,$5::timestamptz-interval '35 days',768)`,
		game, owner, other, older, today)
	var hidden result
	if err := storeAnalytics(ctx, tx, other, request{Game: game}, &hidden); err != nil || len(hidden.StoreAnalytics) != 0 {
		t.Fatalf("private analytics leaked or failed: %+v %v", hidden.StoreAnalytics, err)
	}
	var out result
	if err := storeAnalytics(ctx, tx, owner, request{Game: game}, &out); err != nil || len(out.StoreAnalytics) != 1 {
		t.Fatalf("store analytics: %+v %v", out.StoreAnalytics, err)
	}
	g := out.StoreAnalytics[0]
	if g.Active7 != 2 || g.Active30 != 3 || g.Installs != 3 || g.Updates != 2 {
		t.Fatalf("bad totals: %+v", g)
	}
	var days []struct {
		Day                     string
		WebInstalls, WebUpdates int
		Console                 []struct{ Version, Installs, Updates int }
		Active                  []struct {
			Version *int
			Players int
		}
	}
	if err := json.Unmarshal(g.Days, &days); err != nil || len(days) != 30 {
		t.Fatalf("expected 30 days: %s %v", g.Days, err)
	}
	last := days[29]
	if last.Day != today.Format("2006-01-02") || last.WebInstalls != 3 || last.WebUpdates != 2 ||
		len(last.Console) != 2 || last.Console[0].Version != 512 || last.Console[1].Installs != 7 ||
		len(last.Active) != 2 || last.Active[0].Version == nil || *last.Active[0].Version != 1024 ||
		last.Active[0].Players != 1 || last.Active[1].Version != nil || last.Active[1].Players != 1 {
		t.Fatalf("unexpected last day: %+v", last)
	}
	if len(days[28].Active) != 2 || days[28].Active[0].Version == nil ||
		*days[28].Active[0].Version != 512 || days[28].Active[0].Players != 2 {
		t.Fatalf("previous date did not include the correct version and rolling window: %+v", days[28])
	}
	if len(days[0].Active) != 1 || days[0].Active[0].Version == nil || *days[0].Active[0].Version != 768 ||
		len(days[1].Active) != 0 || len(days[0].Console) != 0 || days[0].WebInstalls != 0 {
		t.Fatalf("incorrect lookback or zero-fill: first=%+v second=%+v", days[0], days[1])
	}
	exec("INSERT INTO store_downloads_daily VALUES ($1,$2::date,8,2)", game, today.AddDate(0, 0, -7).Format("2006-01-02"))
	exec("INSERT INTO console_downloads(game,day,version,installs,updates) VALUES ($1,$2::date,768,1,1)", game, today.AddDate(0, 0, -7).Format("2006-01-02"))
	var short result
	if err := storeAnalytics(ctx, tx, owner, request{Game: game, Period: 7}, &short); err != nil || len(short.StoreAnalytics) != 1 {
		t.Fatalf("short analytics: %+v %v", short.StoreAnalytics, err)
	}
	g = short.StoreAnalytics[0]
	if g.Installs != 3 || g.Active7 != 2 || g.Active30 != 3 {
		t.Fatalf("incorrect short totals: %+v", g)
	}
	if err := json.Unmarshal(g.Days, &days); err != nil || len(days) != 7 || days[0].Day != today.AddDate(0, 0, -6).Format("2006-01-02") || len(days[0].Active) != 2 {
		t.Fatalf("expected 7 days and their lookback: %s %v", g.Days, err)
	}
	var versions []struct{ Version, Installs, Updates, Plays int }
	if err := json.Unmarshal(g.Versions, &versions); err != nil {
		t.Fatal(err)
	}
	for _, v := range versions {
		if v.Version == 768 && (v.Plays != 1 || v.Installs != 0 || v.Updates != 0) ||
			v.Version == 512 && v.Plays != 1 {
			t.Fatalf("out-of-period events in version %d: %+v", v.Version, v)
		}
	}
	var invalid result
	if err := storeAnalytics(ctx, tx, owner, request{Game: game, Period: 8}, &invalid); err != errConflict {
		t.Fatalf("incorrect invalid-period result: %v", err)
	}
}
