package main

import (
	"context"
	"database/sql"
	"errors"
)

type achievementReviewIncomplete struct{ codes string }

func (e *achievementReviewIncomplete) Error() string {
	return "Add an icon and description in Achievements, then submit the build again: " + e.codes
}

var errAchievementReviewManifest = errors.New("Build is missing its achievement declarations. Rebuild and upload with the current Arclet CLI.")

var errAchievementReviewGoal = errors.New("An existing achievement has a different goal. Use a new achievement ID to change its goal.")

func requireBoundAchievementReview(ctx context.Context, tx *sql.Tx, id int64) error {
	var missing bool
	if err := tx.QueryRowContext(ctx, `SELECT
       CASE WHEN jsonb_typeof(p.sdk_manifest->'achievements')='array'
       THEN jsonb_array_length(p.sdk_manifest->'achievements')>0 ELSE false END
       AND NOT EXISTS (SELECT FROM developer_review_achievement_declarations f WHERE f.submission_id=s.id)
       FROM developer_submissions s JOIN developer_projects p ON p.game=s.project WHERE s.id=$1`, id).Scan(&missing); err != nil {
		return err
	}
	if missing {
		return errAchievementReviewManifest
	}
	return nil
}

const reviewPresentationMissing = `SELECT coalesce(string_agg(code, ', ' ORDER BY code),'') FROM (
 SELECT a.id AS code FROM developer_review_achievement_declarations f
 CROSS JOIN LATERAL jsonb_to_recordset(f.declarations) AS a(id text,goal int)
 LEFT JOIN developer_review_achievement_presentation p ON p.submission_id=f.submission_id AND p.code=a.id AND p.goal=a.goal
 WHERE f.submission_id=$1 AND p.code IS NULL ORDER BY a.id LIMIT 8
) missing`

func checkAchievementReview(ctx context.Context, tx *sql.Tx, id int64) error {
	if err := requireBoundAchievementReview(ctx, tx, id); err != nil {
		return err
	}
	var changedGoal bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
       SELECT FROM developer_submissions s
       JOIN developer_review_achievement_declarations f ON f.submission_id=s.id
       JOIN developer_submissions prior ON prior.project=s.project AND prior.id<s.id AND NOT prior.listing_only AND prior.status='published'
       JOIN developer_review_achievement_declarations old ON old.submission_id=prior.id,
       jsonb_to_recordset(f.declarations) AS a(id text,goal int),
       jsonb_to_recordset(old.declarations) AS b(id text,goal int)
       WHERE s.id=$1 AND a.id=b.id AND a.goal<>b.goal
    )`, id).Scan(&changedGoal); err != nil {
		return err
	}
	if changedGoal {
		return errAchievementReviewGoal
	}

	var missing string
	if err := tx.QueryRowContext(ctx, reviewPresentationMissing, id).Scan(&missing); err != nil {
		return err
	}
	if missing != "" {
		return &achievementReviewIncomplete{missing}
	}
	return nil
}

// Store reviews freeze appearance against immutable declarations, not the
// current SDK manifest. Preserve an unchanged achievement's published art
// when there is no replacement draft for the same ID and goal.
func freezeAchievementReview(ctx context.Context, tx *sql.Tx, id int64, game string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO developer_review_achievement_presentation
 (submission_id,code,goal,name_en,name_uk,description_en,description_uk,secret,icon)
 SELECT f.submission_id,a.id,a.goal,coalesce(d.name_en,p.name_en,a.title),coalesce(d.name_uk,p.name_uk,''),
   coalesce(d.description_en,p.description_en,''),coalesce(d.description_uk,p.description_uk,''),
   coalesce(d.secret,p.secret,false),CASE WHEN d.code IS NOT NULL THEN d.icon ELSE p.icon END
 FROM developer_review_achievement_declarations f
 CROSS JOIN LATERAL jsonb_to_recordset(f.declarations) AS a(id text,goal int,title text)
 LEFT JOIN developer_achievement_drafts d ON d.project=$2 AND d.code=a.id
 LEFT JOIN current_achievement_presentation p ON p.project=$2 AND p.code=a.id AND p.goal=a.goal AND d.code IS NULL
 WHERE f.submission_id=$1 AND (d.code IS NULL OR d.goal=a.goal)
 AND octet_length(CASE WHEN d.code IS NOT NULL THEN d.icon ELSE p.icon END)>0
 AND (btrim(coalesce(d.description_en,p.description_en,''))<>'' OR btrim(coalesce(d.description_uk,p.description_uk,''))<>'')`, id, game); err != nil {
		return err
	}
	if err := checkAchievementReview(ctx, tx, id); err != nil {
		return err
	}
	return updateAwardDeviceArt(ctx, tx, `developer_review_achievement_presentation`, `submission_id`, id)
}
