package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

type storeMetrics struct {
	PlayMinutes   int64           `json:"play_minutes"`
	TimedSessions int64           `json:"timed_sessions"`
	Versions      json.RawMessage `json:"versions,omitempty"`
	Days          json.RawMessage `json:"days,omitempty"`
	Game          string          `json:"game"`
	Installs      int64           `json:"installs"`
	Updates       int64           `json:"updates"`
	Active7       int64           `json:"active7"`
	Active30      int64           `json:"active30"`
}

// Metrics access is account-scoped, not implied by tester or reviewer access.
// UNION counts an owner with a separate publisher grant only once.
const storeAnalyticsGames = `SELECT game FROM game_developers WHERE account_id=$1
 UNION SELECT game FROM developer_projects WHERE owner_id=$1`

func storeAnalytics(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if in.Game != "" && !gameID.MatchString(in.Game) {
		return errConflict
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	start7, start30 := today.AddDate(0, 0, -6), today.AddDate(0, 0, -29)
	period := 30
	if in.Game != "" {
		switch in.Period {
		case 0, 30:
		case 7:
			period = 7
		default:
			return errConflict
		}
	}
	start := today.AddDate(0, 0, 1-period)
	rows, err := tx.QueryContext(ctx, `SELECT allowed.game,downloads.installs,downloads.updates,players.active7,players.active30,timed.play_minutes,timed.timed_sessions
 FROM (`+storeAnalyticsGames+`) allowed
 CROSS JOIN LATERAL (
   SELECT coalesce(sum(installs),0) AS installs,coalesce(sum(updates),0) AS updates
   FROM store_downloads_daily WHERE game=allowed.game AND day >= $3::date AND day < $3::date+$6::int
 ) downloads
 CROSS JOIN LATERAL (
   SELECT count(DISTINCT player) FILTER (WHERE created >= $4) AS active7,count(DISTINCT player) AS active30
   FROM activity WHERE game=allowed.game AND created >= $5
 ) players
 CROSS JOIN LATERAL (
   SELECT coalesce(sum(minutes),0) AS play_minutes,count(*) AS timed_sessions
   FROM play_sessions WHERE game=allowed.game AND day >= $3::date AND day < $3::date+$6::int
 ) timed
 WHERE ($2='' OR allowed.game=$2) ORDER BY allowed.game`, uid, in.Game, start.Format("2006-01-02"), start7, start30, period)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var g storeMetrics
		if err := rows.Scan(&g.Game, &g.Installs, &g.Updates, &g.Active7, &g.Active30, &g.PlayMinutes, &g.TimedSessions); err != nil {
			return err
		}
		out.StoreAnalytics = append(out.StoreAnalytics, g)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if in.Game != "" && len(out.StoreAnalytics) == 1 {
		var b []byte
		err = tx.QueryRowContext(ctx, `SELECT coalesce(json_agg(t ORDER BY t.version DESC),'[]') FROM (
 SELECT coalesce(a.version,d.version,p.version) version,coalesce(plays,0) plays,coalesce(completed,0) completed,avg_seconds,
 coalesce(installs,0) installs,coalesce(updates,0) updates,
 coalesce(play_minutes,0) play_minutes,coalesce(timed_sessions,0) timed_sessions FROM
 (SELECT version,count(*) plays,count(seconds) completed,round(avg(seconds)) avg_seconds FROM activity WHERE game=$1 AND created>=$2 AND created<(($3::date+$4::int)::timestamp AT TIME ZONE 'UTC') AND version IS NOT NULL GROUP BY version) a
 FULL JOIN (SELECT version,sum(installs) installs,sum(updates) updates FROM console_downloads WHERE game=$1 AND day>=$3::date AND day<$3::date+$4::int GROUP BY version) d USING(version)
 FULL JOIN (SELECT version,sum(minutes) play_minutes,count(*) timed_sessions FROM play_sessions
  WHERE game=$1 AND day >= $3::date AND day < $3::date+$4::int GROUP BY version) p USING(version)) t`, in.Game, start, start.Format("2006-01-02"), period).Scan(&b)
		if err != nil {
			return err
		}
		out.StoreAnalytics[0].Versions = b
		var days []byte
		err = tx.QueryRowContext(ctx, storeAnalyticsDays, in.Game, start.Format("2006-01-02"), period).Scan(&days)
		out.StoreAnalytics[0].Days = days
	}
	return err
}

// The game has already passed the owner/publisher check in storeAnalytics.
// Count each player once per 7-day window, on the version they launched most
// recently (NULL is retained for older firmware). That makes the stack add up
// to the same unique-player count as the headline.
const storeAnalyticsDays = `
WITH days AS (
 SELECT $2::date + i AS day FROM generate_series(0,$3::int-1) AS i
), last_daily_launch AS (
 SELECT DISTINCT ON (day,player) (created AT TIME ZONE 'UTC')::date AS day,player,version
 FROM activity WHERE game=$1 AND player IS NOT NULL
  AND created >= (($2::date-6)::timestamp AT TIME ZONE 'UTC')
  AND created < (($2::date+$3::int)::timestamp AT TIME ZONE 'UTC')
 ORDER BY day,player,created DESC,id DESC
), weekly_player AS (
 SELECT DISTINCT ON (point,player) day+i AS point,player,version
 FROM last_daily_launch CROSS JOIN generate_series(0,6) AS i
 WHERE day+i >= $2::date AND day+i < $2::date+$3::int
 ORDER BY point,player,day DESC
), weekly_versions AS (
 SELECT point AS day,version,count(*) AS players FROM weekly_player GROUP BY point,version
), activity_series AS (
 SELECT day,json_agg(json_build_object('version',version,'players',players) ORDER BY version DESC NULLS LAST) AS players
 FROM weekly_versions GROUP BY day
), time_series AS (
 SELECT day,sum(minutes) AS play_minutes,count(*) AS timed_sessions FROM play_sessions
 WHERE game=$1 AND day >= $2::date AND day < $2::date+$3::int GROUP BY day
), console_series AS (
 SELECT day,json_agg(json_build_object('version',version,'installs',installs,'updates',updates) ORDER BY version DESC) AS downloads
 FROM console_downloads WHERE game=$1 AND day >= $2::date AND day < $2::date+$3::int GROUP BY day
)
SELECT json_agg(json_build_object(
 'day',to_char(days.day,'YYYY-MM-DD'),'webInstalls',coalesce(w.installs,0),'webUpdates',coalesce(w.updates,0),
 'play_minutes',coalesce(t.play_minutes,0),'timed_sessions',coalesce(t.timed_sessions,0),
 'console',coalesce(c.downloads,'[]'::json),'active',coalesce(a.players,'[]'::json)
) ORDER BY days.day)
FROM days LEFT JOIN store_downloads_daily w ON w.game=$1 AND w.day=days.day
 LEFT JOIN console_series c ON c.day=days.day LEFT JOIN activity_series a ON a.day=days.day
 LEFT JOIN time_series t ON t.day=days.day`
