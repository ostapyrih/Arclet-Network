package main

import (
	"context"
	"database/sql"
)

func privateProfileActivity(ctx context.Context, tx *sql.Tx, account int64, out *result) error {
	return tx.QueryRowContext(ctx, profileActivitySQL, account).Scan(&out.Recent, &out.HasOlderAchievements)
}

// Activity is a real launch. A play_sessions.day is the UTC upload date, not
// a launch (an offline report can sync days later). Do not use it to fabricate
// last_played. Only released declarations define the total, never client reports.
// All rows come from the browser session's account, not a nick in the body.
const profileActivitySQL = `
WITH baseline AS (
 SELECT launch_id,session_revision FROM profile_history_baselines WHERE account_id=$1
), launches AS (
 SELECT DISTINCT ON (game) id,game,title,created
 FROM activity WHERE player=$1 AND id>coalesce((SELECT launch_id FROM baseline),0)
 ORDER BY game,created DESC,id DESC
), times AS (
 SELECT game,sum(minutes) AS play_minutes,max(day) AS report_day
 FROM play_sessions WHERE player=$1
  AND (NOT EXISTS (SELECT FROM baseline) OR profile_revision>(SELECT session_revision FROM baseline))
 GROUP BY game
), awards AS (
 SELECT game,count(*) FILTER (WHERE progress=goal) AS unlocked_count,count(*) AS reports,max(revision) AS award_revision
 FROM profile_presentable_awards WHERE account_id=$1 GROUP BY game
), recent AS (
 SELECT game,l.title,l.created,l.id,t.play_minutes,a.unlocked_count,a.award_revision,t.report_day
 FROM launches l FULL JOIN times t USING(game) FULL JOIN awards a USING(game)
 ORDER BY l.created DESC NULLS LAST,l.id DESC NULLS LAST,
  t.report_day DESC NULLS LAST,a.award_revision DESC NULLS LAST,game
 LIMIT 12
)
SELECT coalesce(json_agg(
 json_build_object('game',r.game,'last_played',to_char(r.created AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"'),
  'play_minutes',r.play_minutes,'achievements',coalesce(b.badges,'[]'))::jsonb
 || CASE WHEN coalesce(r.title,'')<>'' THEN jsonb_build_object('title',r.title) ELSE '{}'::jsonb END
 || CASE WHEN c.total>0 THEN jsonb_build_object('declared_count',c.total,'declared_earned',c.earned) ELSE '{}'::jsonb END
 || CASE WHEN r.unlocked_count IS NOT NULL THEN jsonb_build_object('unlocked_count',r.unlocked_count) ELSE '{}'::jsonb END
 ORDER BY r.created DESC NULLS LAST,r.id DESC NULLS LAST,r.report_day DESC NULLS LAST,r.award_revision DESC NULLS LAST,r.game
),'[]'),
 EXISTS (SELECT FROM awards a LEFT JOIN recent shown USING(game)
  WHERE shown.game IS NULL OR a.reports>least(a.unlocked_count,6))
FROM recent r
CROSS JOIN LATERAL (
 SELECT count(*) AS total,count(*) FILTER (WHERE a.progress=p.goal) AS earned
 FROM current_achievement_presentation p LEFT JOIN profile_visible_awards a
 ON a.game=p.project AND a.account_id=$1 AND a.code=p.code AND a.goal=p.goal
 WHERE p.project=r.game
) c
CROSS JOIN LATERAL (
 SELECT json_agg(json_build_object('code',code,'title',title,'goal',goal,'progress',progress)
  ORDER BY revision DESC,code) AS badges
 FROM (SELECT code,title,goal,progress,revision FROM profile_presentable_awards
  WHERE account_id=$1 AND game=r.game AND progress=goal
  ORDER BY revision DESC,code LIMIT 6) displayed
) b`
