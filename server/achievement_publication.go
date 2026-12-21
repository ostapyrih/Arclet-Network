package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
)

// This facet publishes only web presentation, never the build or the
// player's earned state. Catalog identity is the unsigned uploaded digest,
// not the digest of the .arc after the publisher has re-signed it.
type achievementCatalogReader func(context.Context, string) (catalogGame, error)

func readAchievementCatalog(ctx context.Context, game string) (catalogGame, error) {
	root, _ := hex.DecodeString(storeRoot)
	client := strictStoreCatalogClient()
	return verifiedAchievementCatalog(ctx, game, root, func(ctx context.Context, path string, limit int) ([]byte, error) {
		return storeFetch(ctx, client, path, limit)
	})
}

func verifiedAchievementCatalog(ctx context.Context, game string, root []byte, get fetchFile) (catalogGame, error) {
	games, err := readStoreGames(ctx, root, get, func(g catalogSummary) bool { return g.ID == game })
	if err != nil {
		return catalogGame{}, err
	}
	for _, g := range games {
		if g.ID == game && buildHash.MatchString(g.BuildHash) && g.ReviewID > 0 && buildHash.MatchString(g.SHA512) {
			return g, nil
		}
	}
	return catalogGame{}, errStoreNotFound
}

type achievementPublishIntent struct {
	Digest         string           `json:"build_sha512"`
	ReviewID       int64            `json:"review_id"`
	Revision       int64            `json:"publication_revision"`
	DraftRevisions map[string]int64 `json:"draft_revisions"`
}

func (in achievementPublishIntent) valid() bool {
	if !buildHash.MatchString(in.Digest) || in.ReviewID < 1 || in.Revision < 0 ||
		in.DraftRevisions == nil || len(in.DraftRevisions) > awardDraftLimit {
		return false
	}
	for k, rev := range in.DraftRevisions {
		if !awardCode.MatchString(k) || rev <= 0 {
			return false
		}
	}
	return true
}

const reviewAchievementBuild = `SELECT s.id,s.sha512,b.version,f.declarations
 FROM developer_submissions s
 JOIN LATERAL (SELECT b.version FROM developer_builds b WHERE b.project=s.project AND b.release_digest=s.sha512 LIMIT 1) b ON true
 JOIN developer_review_achievement_declarations f ON f.submission_id=s.id
 WHERE s.project=$1 AND s.status='published' AND NOT s.listing_only
  AND NOT EXISTS(SELECT FROM developer_submissions newer WHERE newer.project=s.project
   AND newer.id>s.id AND newer.status='published' AND NOT newer.listing_only)`

// Compare effective content, not draft revisions: saving the same text or
// toggling unrelated settings must not create another Store publication.
const achievementPresentationChanged = `EXISTS(
 SELECT FROM jsonb_to_recordset(%s) AS a(id text,goal int)
 JOIN developer_achievement_drafts d ON d.project=$1 AND d.code=a.id AND d.goal=a.goal
 LEFT JOIN developer_achievement_publications p ON p.project=$1 AND p.submission_id=%s
 LEFT JOIN current_achievement_presentation v ON v.project=p.project AND v.code=a.id
 WHERE v.code IS NULL OR (v.name_en,v.name_uk,v.description_en,v.description_uk,v.secret,v.icon)
 IS DISTINCT FROM (d.name_en,d.name_uk,d.description_en,d.description_uk,d.secret,d.icon)
)`

const achievementPresentationIncomplete = `EXISTS(
 SELECT FROM jsonb_to_recordset(%s) AS a(id text,goal int)
 JOIN developer_achievement_drafts d ON d.project=$1 AND d.code=a.id AND d.goal=a.goal
 WHERE coalesce(octet_length(d.icon),0)=0 OR (btrim(d.description_en)='' AND btrim(d.description_uk)='')
)`

func achievementPublication(db *sql.DB, readCatalog achievementCatalogReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, ok := developerAccount(w, r, db)
		if !ok {
			return
		}
		realm, err := scopedServicesQuery(r)
		if err != nil {
			http.Error(w, "invalid environment", 400)
			return
		}
		if realm != "" && (realm != realmProduction || !productionServicesDeployment()) {
			http.Error(w, "achievements unavailable in this environment", 409)
			return
		}
		game := r.PathValue("game")
		if !projectID.MatchString(game) {
			http.NotFound(w, r)
			return
		}
		if os.Getenv("ARCLET_ENV") == "development" {
			http.Error(w, "publish disabled in Development", http.StatusConflict)
			return
		}
		ctx := r.Context()
		unavail := func() { http.Error(w, "unavailable", http.StatusServiceUnavailable) }
		var owned bool
		if e := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM developer_projects WHERE game=$1 AND owner_id=$2)", game, uid).Scan(&owned); e != nil {
			unavail()
			return
		}
		if !owned {
			http.NotFound(w, r)
			return
		}
		var revision int64
		var id int64
		var digest string
		var version int
		var snapshot []byte
		if r.Method == http.MethodGet {
			// Bind artwork, descriptions and names to the same current binary as
			// its immutable declarations. Never read a mutable SDK draft here.
			w.Header().Set("Cache-Control", "private, no-store")
			const published = " FROM current_achievement_presentation a JOIN developer_achievement_publications p USING(project)"
			if code := r.PathValue("code"); code != "" {
				if !awardCode.MatchString(code) {
					http.NotFound(w, r)
					return
				}
				var img []byte
				err := db.QueryRowContext(ctx, `WITH latest AS (`+reviewAchievementBuild+`)
 SELECT a.icon`+published+` JOIN latest ON latest.id=p.submission_id
 WHERE a.project=$1 AND a.code=$2 AND a.icon IS NOT NULL`, game, code).Scan(&img)
				if errors.Is(err, sql.ErrNoRows) {
					http.NotFound(w, r)
					return
				}
				if err != nil {
					unavail()
					return
				}
				w.Header().Set("Content-Type", "image/png")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.Write(img)
				return
			}
			var presentation []byte
			var canPublish, incomplete bool
			err := db.QueryRowContext(ctx, `WITH latest AS (`+reviewAchievementBuild+`)
 SELECT latest.id,latest.sha512,latest.version,latest.declarations,
    coalesce((SELECT p.revision FROM developer_achievement_publications p WHERE p.project=$1),0),
    coalesce((SELECT jsonb_object_agg(a.code,jsonb_build_object(
       'name_en',a.name_en,'name_uk',a.name_uk,'description_en',a.description_en,
       'description_uk',a.description_uk,'has_icon',a.icon IS NOT NULL,'secret',a.secret))
       `+published+` WHERE a.project=$1 AND p.submission_id=latest.id),'{}'::jsonb)
 , `+fmt.Sprintf(achievementPresentationChanged, "latest.declarations", "latest.id")+`,
 `+fmt.Sprintf(achievementPresentationIncomplete, "latest.declarations")+`
 FROM latest`, game).Scan(&id, &digest, &version, &snapshot, &revision, &presentation, &canPublish, &incomplete)
			if errors.Is(err, sql.ErrNoRows) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				unavail()
				return
			}
			writeAwardDraftJSON(w, map[string]any{"review_id": id, "build_sha512": digest, "version": version,
				"publication_revision": revision, "can_publish": canPublish && !incomplete, "needs_presentation": incomplete, "declarations": json.RawMessage(snapshot), "presentation": json.RawMessage(presentation)})
			return
		}
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "expected json", http.StatusUnsupportedMediaType)
			return
		}
		var in achievementPublishIntent
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF || !in.valid() {
			http.Error(w, "invalid publication intent", 400)
			return
		}
		// Live verification of the signed Store data, not a mutable SDK draft or
		// a DB review flag alone. Outside the transaction to avoid holding locks
		// while the external catalog is requested.
		catalog, err := readCatalog(ctx, game)
		conflict := func() { http.Error(w, "review, presentation or Store build changed; refresh", http.StatusConflict) }
		if errors.Is(err, errStoreNotFound) {
			conflict()
			return
		}
		if err != nil {
			unavail()
			return
		}
		if catalog.ID != game || catalog.BuildHash != in.Digest || catalog.ReviewID != in.ReviewID {
			conflict()
			return
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			unavail()
			return
		}
		defer tx.Rollback()
		err = tx.QueryRowContext(ctx, "SELECT true FROM developer_projects WHERE game=$1 AND owner_id=$2 FOR UPDATE", game, uid).Scan(&owned)
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			unavail()
			return
		}
		err = tx.QueryRowContext(ctx, reviewAchievementBuild, game).Scan(&id, &digest, &version, &snapshot)
		if errors.Is(err, sql.ErrNoRows) {
			conflict()
			return
		}
		if err != nil {
			unavail()
			return
		}
		if id != in.ReviewID || digest != in.Digest || catalog.Version != fmt.Sprintf("%d.%d.%d", version>>16, version>>8&255, version&255) {
			conflict()
			return
		}
		err = tx.QueryRowContext(ctx, "SELECT coalesce((SELECT revision FROM developer_achievement_publications WHERE project=$1),0)", game).Scan(&revision)
		if err != nil {
			unavail()
			return
		}
		if revision != in.Revision {
			conflict()
			return
		}
		var changed bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM developer_submissions prior
  JOIN developer_review_achievement_declarations f ON f.submission_id=prior.id,
  jsonb_array_elements(f.declarations) old, jsonb_array_elements($3::jsonb) current
  WHERE prior.project=$1 AND prior.id<$2 AND prior.status='published' AND NOT prior.listing_only
  AND old->>'id'=current->>'id' AND old->>'goal'<>current->>'goal')
    OR EXISTS (SELECT FROM developer_achievement_drafts d
     JOIN jsonb_to_recordset($3::jsonb) AS a(id text,goal int) ON d.code=a.id
     WHERE d.project=$1 AND d.goal<>a.goal)`, game, id, string(snapshot)).Scan(&changed)
		if err != nil {
			unavail()
			return
		}
		if changed {
			http.Error(w, "existing achievement ID has a different goal; use a new ID", http.StatusConflict)
			return
		}
		// A stale or SDK-only draft is never silently selected for publication.
		var marked []byte
		err = tx.QueryRowContext(ctx, `SELECT coalesce(jsonb_object_agg(d.code,d.revision),'{}')
   FROM developer_achievement_drafts d JOIN jsonb_to_recordset($2::jsonb) AS a(id text,goal int) ON d.code=a.id AND d.goal=a.goal
   WHERE d.project=$1`, game, string(snapshot)).Scan(&marked)
		if err != nil {
			unavail()
			return
		}
		var snapshotRevs map[string]int64
		if json.Unmarshal(marked, &snapshotRevs) != nil {
			unavail()
			return
		}
		if len(snapshotRevs) != len(in.DraftRevisions) {
			conflict()
			return
		}
		for code, rev := range snapshotRevs {
			if in.DraftRevisions[code] != rev {
				conflict()
				return
			}
		}
		var incomplete bool
		err = tx.QueryRowContext(ctx, `SELECT `+fmt.Sprintf(achievementPresentationChanged, "$3::jsonb", "$2")+
			`, `+fmt.Sprintf(achievementPresentationIncomplete, "$3::jsonb"), game, id, string(snapshot)).Scan(&changed, &incomplete)
		if err != nil {
			unavail()
			return
		}
		if !changed {
			http.Error(w, "No changes to publish", http.StatusConflict)
			return
		}
		if incomplete {
			http.Error(w, "Add an icon and description to each achievement draft", http.StatusUnprocessableEntity)
			return
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM developer_published_achievement_presentation a
            USING developer_achievement_publications p WHERE a.project=$1 AND p.project=a.project AND p.submission_id<>$2`, game, id); err != nil {
			unavail()
			return
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO developer_achievement_publications VALUES($1,$2,1) ON CONFLICT(project) DO UPDATE
    SET submission_id=excluded.submission_id,revision=developer_achievement_publications.revision+1`, game, id)
		if err != nil {
			unavail()
			return
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO developer_published_achievement_presentation(project,code,goal,name_en,name_uk,description_en,description_uk,secret,icon)
   SELECT $1,a.id,a.goal,coalesce(d.name_en,a.title),coalesce(d.name_uk,''),coalesce(d.description_en,''),coalesce(d.description_uk,''),
    coalesce(d.secret,false),d.icon FROM jsonb_to_recordset($2::jsonb) AS a(id text,goal int,title text)
    LEFT JOIN developer_achievement_drafts d ON d.project=$1 AND d.code=a.id AND d.goal=a.goal
    ON CONFLICT(project,code) DO UPDATE SET
     name_en=excluded.name_en,name_uk=excluded.name_uk,description_en=excluded.description_en,
     description_uk=excluded.description_uk,secret=excluded.secret,icon=excluded.icon
    WHERE EXISTS(SELECT FROM developer_achievement_drafts d WHERE d.project=$1 AND d.code=excluded.code AND d.goal=excluded.goal)`, game, string(snapshot))
		if err == nil {
			err = storeAwardDeviceArt(ctx, tx, game)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO developer_secret_achievement_codes(project,code)
			 SELECT project,code FROM developer_published_achievement_presentation WHERE project=$1 AND secret
			 ON CONFLICT DO NOTHING`, game)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM developer_secret_achievement_codes k
			 USING developer_published_achievement_presentation p
			 WHERE k.project=$1 AND p.project=k.project AND p.code=k.code AND NOT p.secret`, game)
		}
		if err != nil || tx.Commit() != nil {
			unavail()
			return
		}
		writeAwardDraftJSON(w, map[string]int64{"publication_revision": revision + 1})
	}
}
