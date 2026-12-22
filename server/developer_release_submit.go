package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

type submitRefusal string

func (e submitRefusal) Error() string { return string(e) }

// submitRelease sends one built release to review with the saved Store listing.
// It uses the same rules as the Developer Console, but names what is missing.
// Approval and publication stay with a reviewer signed in on the website.
func submitRelease(ctx context.Context, tx *sql.Tx, uid int64, game string, version int) error {
	var source string
	err := tx.QueryRowContext(ctx, `SELECT r.source_digest FROM developer_projects p
	 JOIN developer_releases r ON r.project=p.game AND r.version=$3
	 WHERE p.game=$1 AND p.owner_id=$2 FOR UPDATE OF p`, game, uid, version).Scan(&source)
	if err != nil {
		return err
	}
	var working, built, genre, submitted, open, newer bool
	var screens int
	err = tx.QueryRowContext(ctx, `SELECT
	 EXISTS(SELECT FROM developer_release_targets WHERE project=p.game AND version=$2 AND status IN ('queued','building')),
	 EXISTS(SELECT FROM developer_builds WHERE project=p.game AND source_digest=$3),
	 p.genre IS NOT NULL,
	 (SELECT count(DISTINCT value) FROM jsonb_each_text(p.assets) WHERE key ~ '^screen[1-6]$'),
	 EXISTS(SELECT FROM developer_submissions WHERE project=p.game AND sha512=$3 AND status IN ('review','approved','published')),
	 EXISTS(SELECT FROM developer_submissions WHERE project=p.game AND (status='review' OR status='approved' AND (NOT listing_only OR dispatch_at IS NOT NULL))),
	 $4::integer>=$2 OR EXISTS(SELECT FROM developer_submissions s JOIN developer_builds b ON b.project=s.project AND b.release_digest=s.sha512
	  WHERE s.project=p.game AND s.status='published' AND b.version>=$2)
	 FROM developer_projects p WHERE p.game=$1`, game, version, source, legacyVersion(game)).
		Scan(&working, &built, &genre, &screens, &submitted, &open, &newer)
	if err != nil {
		return err
	}
	var missing []string
	if !genre {
		missing = append(missing, "choose a category")
	}
	if screens < 2 {
		missing = append(missing, "add at least two different screenshots")
	}
	switch {
	case submitted:
		return nil // the same command again shows the state
	case working:
		return submitRefusal("This version is still being built.")
	case !built:
		return submitRefusal("This version has no finished build.")
	case newer:
		return submitRefusal("This or a newer version is already in the Store. Raise the version in game.json and upload again.")
	case open:
		return submitRefusal("Another review is already open for this game.")
	case missing != nil:
		return submitRefusal("The Store listing is not ready: " + strings.Join(missing, " and ") +
			". Set them in game.json and run arclet services, or use the Developer Console.")
	}
	return developerProject(ctx, tx, uid, request{Action: "submit", Game: game, Code: source}, &result{})
}

func developerReleaseSubmit(db *sql.DB) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, ok := releaseUploader(w, r, db)
		if !ok {
			return
		}
		game := r.PathValue("game")
		version, ok := packVersion(r.PathValue("version"))
		if !ok || !projectID.MatchString(game) {
			http.NotFound(w, r)
			return
		}
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		defer tx.Rollback()
		if err = submitRelease(r.Context(), tx, uid, game, version); err == nil {
			err = tx.Commit()
		}
		var refusal submitRefusal
		var award *achievementReviewIncomplete
		switch {
		case err == nil:
			sendRelease(w, r, db, game, version, http.StatusOK)
		case errors.Is(err, sql.ErrNoRows):
			http.NotFound(w, r)
		case errors.As(err, &refusal), errors.As(err, &award), errors.Is(err, currentGameSDKRequired),
			errors.Is(err, errAchievementReviewManifest), errors.Is(err, errAchievementReviewGoal):
			http.Error(w, err.Error(), http.StatusConflict)
		case errors.Is(err, errConflict):
			http.Error(w, "The project changed meanwhile; submit again.", http.StatusConflict)
		default:
			http.Error(w, "could not submit the release; retry shortly", http.StatusServiceUnavailable)
		}
	})
}
