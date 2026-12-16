package main

import (
	"context"
	"database/sql"
	"time"
)

func storeAnalyticsOverview(ctx context.Context, tx *sql.Tx, uid int64, period int, out *result) error {
	if period != 7 && period != 30 {
		return errConflict
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	first := today.AddDate(0, 0, 1-period)
	var overview []byte
	if err := tx.QueryRowContext(ctx, storeOverviewSQL, uid, first.Format(time.DateOnly), today.Format(time.DateOnly)).Scan(&overview); err != nil {
		return err
	}
	out.Overview = overview
	return nil
}

// One snapshot for the headline, chart and rows. Only the owner can see a
// draft title. A metrics-only grant can still report on an exact game ID.
// Keep the six extra launch dates for the first rolling point, not the totals.
const storeOverviewSQL = `
WITH allowed AS (` + storeAnalyticsGames + `),
days AS (
 SELECT $2::date + i AS day FROM generate_series(0,$3::date-$2::date) AS i
), downloads AS (
 SELECT game,day,installs AS web,0 AS console,updates
 FROM store_downloads_daily JOIN allowed USING(game)
 WHERE day BETWEEN $2::date AND $3::date
 UNION ALL
 SELECT game,day,0,installs,updates
 FROM console_downloads JOIN allowed USING(game)
 WHERE day BETWEEN $2::date AND $3::date
), timed AS (
 SELECT game,day,sum(minutes) AS play_minutes,count(*) AS timed_sessions
 FROM play_sessions JOIN allowed USING(game)
 WHERE day BETWEEN $2::date AND $3::date GROUP BY game,day
), launches AS (
 SELECT DISTINCT game,player,(created AT TIME ZONE 'UTC')::date AS day
 FROM activity JOIN allowed USING(game)
 WHERE player IS NOT NULL AND created >= (($2::date-6)::timestamp AT TIME ZONE 'UTC')
  AND created < (($3::date+1)::timestamp AT TIME ZONE 'UTC')
), weekly AS (
 SELECT day+i AS day,count(DISTINCT player) AS active_players_7d
 FROM launches CROSS JOIN generate_series(0,6) AS i
 WHERE day+i BETWEEN $2::date AND $3::date
 GROUP BY day+i
), daily AS (
 SELECT to_char(day,'YYYY-MM-DD') AS date,coalesce(web,0) AS web_installs,
  coalesce(console,0) AS console_installs,coalesce(active_players_7d,0) AS active_players_7d,
  coalesce(play_minutes,0) AS play_minutes,coalesce(timed_sessions,0) AS timed_sessions
 FROM days LEFT JOIN weekly USING(day)
 LEFT JOIN (SELECT day,sum(web) AS web,sum(console) AS console FROM downloads GROUP BY day) d USING(day)
 LEFT JOIN (SELECT day,sum(play_minutes) AS play_minutes,sum(timed_sessions) AS timed_sessions FROM timed GROUP BY day) t USING(day)
), games AS (
 SELECT a.game,coalesce(nullif(p.title_en,''),nullif(p.title,''),a.game) AS title,
  coalesce(d.installs,0) AS installs,coalesce(d.updates,0) AS updates,coalesce(l.active_players,0) AS active_players,
  coalesce(t.play_minutes,0) AS play_minutes,coalesce(t.timed_sessions,0) AS timed_sessions
 FROM allowed a LEFT JOIN developer_projects p ON p.game=a.game AND p.owner_id=$1
 LEFT JOIN (SELECT game,sum(web+console) AS installs,sum(updates) AS updates FROM downloads GROUP BY game) d ON d.game=a.game
 LEFT JOIN (SELECT game,count(DISTINCT player) AS active_players FROM launches WHERE day >= $2::date GROUP BY game) l ON l.game=a.game
 LEFT JOIN (SELECT game,sum(play_minutes) AS play_minutes,sum(timed_sessions) AS timed_sessions FROM timed GROUP BY game) t ON t.game=a.game
)
SELECT json_build_object(
 'installs',coalesce(sum(installs),0),'updates',coalesce(sum(updates),0),
 'play_minutes',coalesce(sum(play_minutes),0),'timed_sessions',coalesce(sum(timed_sessions),0),
 'active_players',(SELECT count(DISTINCT player) FROM launches WHERE day >= $2::date),
 'days',(SELECT json_agg(daily ORDER BY date) FROM daily),
 'games',coalesce(json_agg(games ORDER BY title,game),'[]'::json)
) FROM games`
