package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

type storeMetrics struct {
	Versions json.RawMessage `json:"versions,omitempty"`
	Game     string          `json:"game"`
	Installs int64           `json:"installs"`
	Updates  int64           `json:"updates"`
	Active7  int64           `json:"active7"`
	Active30 int64           `json:"active30"`
}

func storeAnalytics(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if in.Game != "" && !gameID.MatchString(in.Game) {
		return errConflict
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	start7, start30 := today.AddDate(0, 0, -6), today.AddDate(0, 0, -29)
	rows, err := tx.QueryContext(ctx, `SELECT allowed.game,downloads.installs,downloads.updates,players.active7,players.active30
 FROM (SELECT game FROM game_developers WHERE account_id=$1
       UNION SELECT game FROM developer_projects WHERE owner_id=$1) allowed
 CROSS JOIN LATERAL (
   SELECT coalesce(sum(installs),0) AS installs,coalesce(sum(updates),0) AS updates
   FROM store_downloads_daily WHERE game=allowed.game AND day >= $3::text::date
 ) downloads
 CROSS JOIN LATERAL (
   SELECT count(DISTINCT player) FILTER (WHERE created >= $4) AS active7,count(DISTINCT player) AS active30
   FROM activity WHERE game=allowed.game AND created >= $5
 ) players
 WHERE ($2='' OR allowed.game=$2) ORDER BY allowed.game`, uid, in.Game, start30.Format("2006-01-02"), start7, start30)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var g storeMetrics
		if err := rows.Scan(&g.Game, &g.Installs, &g.Updates, &g.Active7, &g.Active30); err != nil {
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
 SELECT coalesce(a.version,d.version) version,coalesce(plays,0) plays,coalesce(completed,0) completed,avg_seconds,
 coalesce(installs,0) installs,coalesce(updates,0) updates FROM
 (SELECT version,count(*) plays,count(seconds) completed,round(avg(seconds)) avg_seconds FROM activity WHERE game=$1 AND created>=$2 AND version IS NOT NULL GROUP BY version) a
 FULL JOIN (SELECT version,sum(installs) installs,sum(updates) updates FROM console_downloads WHERE game=$1 AND day>=$3::text::date GROUP BY version) d USING(version)) t`, in.Game, start30, start30.Format("2006-01-02")).Scan(&b)
		out.StoreAnalytics[0].Versions = b
	}
	return err
}
