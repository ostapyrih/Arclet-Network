package main

import (
	"context"
	"database/sql"
	"time"
)

type storeMetrics struct {
	Game     string `json:"game"`
	Installs int64  `json:"installs"`
	Updates  int64  `json:"updates"`
	Active7  int64  `json:"active7"`
	Active30 int64  `json:"active30"`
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
	return rows.Err()
}
