package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
)

// Browser-session view. Never use a caller-supplied nick/account. Locked
// secrets expose only an anonymous placeholder, including for icon URLs.
func playerAchievementPresentation(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, ok := developerAccount(w, r, db)
		if !ok {
			return
		}
		game := r.PathValue("game")
		code := r.PathValue("code")
		if !projectID.MatchString(game) || code != "" && !awardCode.MatchString(code) {
			http.NotFound(w, r)
			return
		}
		ctx := r.Context()
		const joined = ` FROM current_achievement_presentation p
    LEFT JOIN profile_visible_awards a ON a.account_id=$2 AND a.game=p.project AND a.code=p.code AND a.goal=p.goal
    WHERE p.project=$1`
		const earned = `coalesce(a.progress=p.goal,false)`
		unavailable := func() { http.Error(w, "unavailable", http.StatusServiceUnavailable) }
		if code != "" {
			var img []byte
			err := db.QueryRowContext(ctx, "SELECT p.icon"+joined+" AND p.code=$3 AND p.icon IS NOT NULL AND (NOT p.secret OR "+earned+")", game, uid, code).Scan(&img)
			if errors.Is(err, sql.ErrNoRows) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				unavailable()
				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Write(img)
			return
		}
		var raw []byte
		var total, unlocked int
		err := db.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER(WHERE `+earned+`),
   coalesce(jsonb_agg(CASE WHEN p.secret AND NOT `+earned+` THEN '{"state":"secret"}'::jsonb ELSE
     jsonb_build_object('code',p.code,'name',jsonb_build_object('en',p.name_en,'uk',p.name_uk),
      'description',jsonb_build_object('en',p.description_en,'uk',p.description_uk),
      'goal',p.goal,'progress',coalesce(a.progress,0),'has_icon',p.icon IS NOT NULL,'state',CASE WHEN `+earned+` THEN 'earned' ELSE 'locked' END)
    END ORDER BY `+earned+` DESC,CASE WHEN NOT p.secret OR `+earned+` THEN p.code ELSE '' END),'[]')`+joined, game, uid).Scan(&total, &unlocked, &raw)
		if err != nil {
			unavailable()
			return
		}
		if total == 0 {
			http.NotFound(w, r)
			return
		}
		var prior []byte
		err = db.QueryRowContext(ctx, `SELECT coalesce(jsonb_agg(to_jsonb(older)),'[]') FROM (
		 SELECT a.title,a.goal,a.code FROM profile_presentable_awards a
		 WHERE a.account_id=$2 AND a.game=$1 AND a.progress=a.goal
		 AND NOT EXISTS(SELECT FROM current_achievement_presentation p WHERE p.project=$1 AND p.code=a.code)
		 ORDER BY a.revision DESC LIMIT 20
		) older`, game, uid).Scan(&prior)
		if err != nil {
			unavailable()
			return
		}
		writeAwardDraftJSON(w, map[string]any{"total": total, "earned": unlocked, "achievements": json.RawMessage(raw),
			"previously_earned": json.RawMessage(prior)})
	}
}
