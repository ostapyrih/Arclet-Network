package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"strings"
)

var projectID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,26}$`)
var buildHash = regexp.MustCompile(`^[a-f0-9]{128}$`)

// Compare with the most recent accepted listing, including metadata shipped
// with a full build. Services share the draft revision, so a revision change
// alone is not evidence that there is anything to review.
const listingBaselineJoin = ` LEFT JOIN LATERAL (
 SELECT s.id,s.title,s.description,s.title_en,s.description_en,s.assets,s.removed_assets,s.genre
 FROM developer_submissions s WHERE s.project=p.game
  AND (s.status='published' OR s.listing_only AND s.status='approved')
 ORDER BY s.id DESC LIMIT 1
) baseline ON true `

// A listing may omit the gallery to inherit it. A full build resets the
// inheritance chain. Compare the ordered images, not gaps in slot numbers.
const listingGalleryJoin = ` LEFT JOIN LATERAL (
 SELECT s.assets FROM developer_submissions s WHERE s.project=p.game
  AND (s.status='published' OR s.listing_only AND s.status='approved')
  AND (NOT s.listing_only OR s.assets ?| ARRAY['screen1','screen2','screen3','screen4','screen5','screen6'])
 ORDER BY s.id DESC LIMIT 1
) gallery ON true CROSS JOIN LATERAL (
 SELECT (SELECT jsonb_agg(value ORDER BY key) FROM jsonb_each(p.assets) WHERE key ~ '^screen[1-6]$') AS saved,
   coalesce((SELECT jsonb_agg(value ORDER BY key) FROM jsonb_each(gallery.assets) WHERE key ~ '^screen[1-6]$'),
     CASE WHEN gallery.assets IS NULL THEN legacy->'screenshots' END) AS accepted
) shots `

// Resolve the same language fallbacks as Store, not raw database columns.
// Operator-imported projects can have just a title. Keep their inherited
// descriptions on the first media-only submission instead of publishing blanks.
const listingDiffJoin = listingGalleryJoin + ` CROSS JOIN LATERAL (
 SELECT p.description='' AND p.description_en='' AND
   (baseline.id IS NULL OR (baseline.description,baseline.description_en)=(legacy->>'uk',legacy->>'en'))
   AND jsonb_typeof(legacy)='object' AS inherit_copy
) imported CROSS JOIN LATERAL (
 SELECT CASE WHEN inherit_copy THEN legacy->>'uk' ELSE p.description END AS uk,
        CASE WHEN inherit_copy THEN legacy->>'en' ELSE p.description_en END AS en
) draft CROSS JOIN LATERAL (
 SELECT array_remove(ARRAY[
   CASE WHEN (coalesce(nullif(p.title,''),p.title_en),coalesce(nullif(p.title_en,''),p.title))
    IS DISTINCT FROM (coalesce(nullif(baseline.title,''),baseline.title_en,legacy->>'name'),
                      coalesce(nullif(baseline.title_en,''),baseline.title,legacy->>'name')) THEN 'title' END,
   CASE WHEN (coalesce(nullif(draft.uk,''),draft.en),coalesce(nullif(draft.en,''),draft.uk))
    IS DISTINCT FROM (coalesce(nullif(baseline.description,''),baseline.description_en,legacy->>'uk'),
                      coalesce(nullif(baseline.description_en,''),baseline.description,legacy->>'en')) THEN 'description' END,
   CASE WHEN coalesce(p.genre,legacy->>'genre') IS DISTINCT FROM coalesce(baseline.genre,legacy->>'genre') THEN 'genre' END,
   CASE WHEN p.assets->>'cover' IS DISTINCT FROM baseline.assets->>'cover'
    OR NOT (p.assets ? 'cover') AND ('cover'=ANY(p.listing_removed_assets)) <>
       coalesce('cover'=ANY(baseline.removed_assets),false) THEN 'cover' END,
   CASE WHEN p.assets->>'icon' IS DISTINCT FROM baseline.assets->>'icon'
    OR NOT (p.assets ? 'icon') AND ('icon'=ANY(p.listing_removed_assets)) <>
       coalesce('icon'=ANY(baseline.removed_assets),false) THEN 'icon' END,
   CASE WHEN shots.saved IS NOT NULL AND shots.saved IS DISTINCT FROM shots.accepted THEN 'screenshots' END
 ],NULL) AS changes
) diff `

const listingHasChanges = `(baseline.id IS NOT NULL OR jsonb_typeof(legacy)='object') AND cardinality(diff.changes)>0`

// These two bundled releases originally shipped without a Network submission
// or uploaded media. The ordered filenames below are SHA-512s of the original
// Arclet-Store/screenshots/<game>/screen*.png, copied verbatim by publish.py.
// Only use them until an accepted gallery or a full build supersedes them.
func legacyListingBaseline(game string) string {
	switch game {
	case "ardubreakout":
		return `{
  "name": "ArduBreakout",
  "genre": "arcade",
  "en": "Break every brick with the ball and the paddle. High scores are kept.",
  "uk": "Розбий усі цеглинки м'ячем і ракеткою. Рекорди зберігаються.",
  "screenshots": [
    "8bc08340ae40ed30c06027ad8c6689b0318a4c640403fef90519ea6fa244c2f412b364cd3cad693a80eae1c67d217ff3a73e2121f28dcdb7171402f9d7c162a1.png",
    "395d6f0f46f36361dc92c6f094daef5d2703090907ce4a3850270a86ab548cddf67d5fc2c66664d8bbdc734911f6445ea2a49c00cde43c637d1fdc9c623bf1bb.png"
  ]
}`
	case "arduventure":
		return `{
  "name": "Arduventure",
  "genre": "rpg",
  "en": "Free, unofficial native Arclet port of the complete Arduventure 1.0.1 action RPG by TEAM a.r.g. Explore the world, talk to its people, fight monsters, find items and level up.",
  "uk": "Безкоштовний неофіційний порт повної рольової пригоди Arduventure 1.0.1 від TEAM a.r.g. для Arclet. Досліджуй світ, спілкуйся з його мешканцями, бийся з монстрами, знаходь предмети й підвищуй рівень.",
  "screenshots": [
    "847c6e822d3d74503dd3ac4cff0649f004b34137ec9b0264005f0327f1985cd988aa4a40e2f8283883011175d30bb93d84880fa87c9d863f9f91df72d8d8ad3c.png",
    "011d6c35b074668cd4983f59c850fa9ca72befd6f5bb3feb356ae1dbc3cf72ee8f4f326abb770c09fbe8380f5e4bf2ef61e9f43df92bd394f38213af4ed56602.png",
    "1ffbcc16fdbbaca612278dff944a5d26ade41ca88e10aeb9ab98cc8fcedab3ba8890f669843a3adc3c177d73f8d48b192beae8f4d627abff12fd38615709bc09.png"
  ]
}`
	default:
		return "null"
	}
}

// Confirm the SDK on the authenticated, immutable build row, never on a listing draft.
func requireCurrentBuildSDK(ctx context.Context, tx *sql.Tx, query string, args ...any) error {
	var pin sql.NullString
	err := tx.QueryRowContext(ctx, query, args...).Scan(&pin)
	if err == sql.ErrNoRows {
		return errConflict
	}
	if err != nil {
		return err
	}
	if !pin.Valid || !acceptedGameSDK(pin.String) {
		return currentGameSDKRequired
	}
	return nil
}

func developerProject(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if os.Getenv("ARCLET_ENV") == "development" {
		out.Environment = "development"
	}
	switch in.Action {
	case "testConsole":
		return queueTest(ctx, tx, uid, in, out)
	case "invite", "uninvite", "createInvite", "revokeInvite", "acceptInvite", "publishTestBuild":
		return editTestGroup(ctx, tx, uid, in, out)
	case "activateTest":
		return activateTest(ctx, tx, uid, in, fetchTest)
	case "probeRuntime":
		return probeRuntime(ctx, tx, uid, in, out)
	case "cliApprove", "cliTokens", "cliRevoke":
		return cliBrowser(ctx, tx, uid, in, out)
	}
	if in.Game != "" && !projectID.MatchString(in.Game) {
		return errConflict
	}
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM developer_reviewers WHERE account_id=$1)", uid).Scan(&out.Reviewer); err != nil {
		return err
	}
	title, description := strings.TrimSpace(in.Text), strings.TrimSpace(in.Detail)
	titleEN, descriptionEN := strings.TrimSpace(in.TitleEN), strings.TrimSpace(in.DescriptionEN)
	if in.Action == "create" || in.Action == "edit" {
		if in.Game == "" || title == "" && titleEN == "" || len(title) > 96 || len(description) > 4000 ||
			len(titleEN) > 96 || len(descriptionEN) > 4000 ||
			strings.ContainsRune(title+description+titleEN+descriptionEN, 0) {
			return errConflict
		}
	}
	var data []byte
	var err error
	switch in.Action {
	case "list":
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(json_agg(p ORDER BY p.game),'[]')
		 FROM (SELECT game,coalesce(nullif(title_en,''),title) AS title,
		  coalesce(nullif(description_en,''),description) AS description,owner_id=$1 AS owned,
		  open_review.review_kind,open_review.review_status
		  FROM developer_projects p LEFT JOIN LATERAL (
		   SELECT CASE WHEN s.listing_only THEN 'listing' ELSE 'build' END AS review_kind,s.status AS review_status
		   FROM developer_submissions s WHERE p.owner_id=$1 AND s.project=p.game
		   AND (s.status='review' OR (s.status='approved' AND (NOT s.listing_only OR s.dispatch_at IS NOT NULL)))
		  ) open_review ON true
		  WHERE owner_id=$1 OR EXISTS(SELECT FROM developer_testers WHERE project=p.game AND account_id=$1)) p`, uid).Scan(&data)
	case "get":
		err = tx.QueryRowContext(ctx, `SELECT json_build_object('game',p.game,'title',p.title,'description',p.description,
		 'title_en',p.title_en,'description_en',p.description_en,'assets',p.assets,'genre',p.genre,'owned',owner_id=$2,
		 'listing_review_allowed',owner_id=$2 AND ($3::integer>0 OR EXISTS(
		   SELECT FROM developer_submissions released WHERE released.project=p.game
		   AND NOT released.listing_only AND released.status='published')),
		 'listing_has_changes',owner_id=$2 AND (`+listingHasChanges+`),
		 'listing_changes',CASE WHEN owner_id=$2 AND (baseline.id IS NOT NULL OR $3::integer>0) THEN diff.changes END,'legacy_version',$3::integer,
		 'cover_removed',owner_id=$2 AND 'cover'=ANY(p.listing_removed_assets) AND NOT (p.assets ? 'cover'),
		 'listing_revision',p.services_revision,'source_upload_bytes',CASE WHEN p.owner_id=$2 THEN $6::integer ELSE 0 END,
		 'icon_removed',owner_id=$2 AND 'icon'=ANY(p.listing_removed_assets),
		 'test_group',CASE WHEN owner_id=$2 THEN `+testerGroupView+` END,
		 'testers',CASE WHEN owner_id=$2 THEN COALESCE((SELECT json_agg(a.nick ORDER BY a.nick)
		   FROM developer_testers t JOIN accounts a ON a.id=t.account_id WHERE t.project=p.game),'[]') ELSE '[]' END,
		 'uploads',CASE WHEN owner_id=$2 THEN COALESCE((SELECT json_agg(u ORDER BY u.version DESC) FROM
		   (SELECT r.version,r.source_digest,r.source_bytes,r.sdk,r.created_at,(SELECT json_agg(json_build_object(
		     'target',t.target,'status',t.status,'error',t.error,'compiler',t.compiler,'sha512',t.sha512) ORDER BY t.target)
		     FROM developer_release_targets t WHERE (t.project,t.version)=(r.project,r.version)) AS targets
		    FROM developer_releases r WHERE r.project=$1) u),'[]') ELSE '[]' END,
		 'builds',COALESCE((SELECT json_agg(b ORDER BY b.created_at DESC,b.target) FROM
		   (SELECT b.sha512,b.release_digest,b.target,b.version,b.bytes,b.architectures,b.policy,b.created_at,b.original_release,b.compatibility,b.package_inspection,b.test_shared,
		      CASE WHEN NOT (`+storeReleasedBuild+`) THEN to_char(b.test_expires_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"') END AS test_expires_at,
		      CASE WHEN NOT (`+storeReleasedBuild+`) THEN NOT (`+testPermitLive+`) END AS test_expired,
		      (`+storeReleasedBuild+`) AS published
		    FROM developer_builds b WHERE b.project=$1 AND (p.owner_id=$2 OR (`+groupVisibleBuild+`))) b),'[]'),
		 'submissions',CASE WHEN owner_id=$2 THEN COALESCE((SELECT json_agg(s ORDER BY s.id DESC) FROM
		   (SELECT s.id,s.sha512,s.listing_only,s.status,s.comment,s.dispatch_at,s.workflow_run,s.workflow_failed,CASE WHEN b.wasm THEN
		    EXISTS(SELECT FROM match_modules WHERE game=s.project AND version=b.version) END AS wasm_registered
		    FROM developer_submissions s LEFT JOIN LATERAL (SELECT b.version,strpos(b.architectures,'WASM')>0 AS wasm
		     FROM developer_builds b WHERE b.project=s.project AND b.release_digest=s.sha512 LIMIT 1) b ON true
		    WHERE s.project=$1) s),'[]') ELSE '[]' END)
		 FROM developer_projects p `+listingBaselineJoin+` CROSS JOIN (SELECT $4::jsonb AS legacy) initial `+listingDiffJoin+`
		 WHERE game=$1 AND (owner_id=$2 OR
		   EXISTS(SELECT FROM developer_testers WHERE project=p.game AND account_id=$2))`, in.Game, uid, legacyVersion(in.Game), legacyListingBaseline(in.Game), testGroupLimit, in.sourceUploadLimit).Scan(&data)
	case "create":
		if legacyGame(in.Game) || in.Game == "pixel-yard" {
			return errConflict
		}
		var game string
		err = tx.QueryRowContext(ctx, `INSERT INTO developer_projects(game,owner_id,title,description,title_en,description_en)
		 SELECT $1,$2,$3,$4,$5,$6 WHERE NOT EXISTS(SELECT FROM game_developers WHERE game=$1)
		  AND NOT EXISTS(SELECT FROM service_usage WHERE game=$1)
		  AND NOT EXISTS(SELECT FROM match_modules WHERE game=$1)
		 RETURNING game`, in.Game, uid, title, description, titleEN, descriptionEN).Scan(&game)
		if err == sql.ErrNoRows {
			return errConflict
		}
	case "edit":
		var game string
		err = tx.QueryRowContext(ctx, `UPDATE developer_projects SET services_revision=services_revision+1,title=$3,description=$4,title_en=$5,description_en=$6,updated_at=now()
		 WHERE game=$1 AND owner_id=$2 RETURNING game`, in.Game, uid, title, description, titleEN, descriptionEN).Scan(&game)
	case "swapScreens":
		if !screenshotSlot(in.Code) || !screenshotSlot(in.Text) || in.Code == in.Text {
			return errConflict
		}
		var game string
		err = tx.QueryRowContext(ctx, `UPDATE developer_projects SET services_revision=services_revision+1,assets=assets ||
		 jsonb_build_object($3::text,assets->($4::text),$4::text,assets->($3::text)),updated_at=now()
		 WHERE game=$1 AND owner_id=$2 AND assets ? $3 AND assets ? $4 RETURNING game`,
			in.Game, uid, in.Code, in.Text).Scan(&game)
	case "moveScreen":
		if !screenshotSlot(in.Code) || !screenshotSlot(in.Text) || in.Code == in.Text {
			return errConflict
		}
		var raw []byte
		if err := tx.QueryRowContext(ctx, `SELECT assets FROM developer_projects
		 WHERE game=$1 AND owner_id=$2 AND assets ? $3 AND assets ? $4 FOR UPDATE`,
			in.Game, uid, in.Code, in.Text).Scan(&raw); err != nil {
			return err
		}
		var assets map[string]string
		if err := json.Unmarshal(raw, &assets); err != nil {
			return err
		}
		slots := make([]string, 0, 6)
		for slot := range assets {
			if screenshotSlot(slot) {
				slots = append(slots, slot)
			}
		}
		sort.Strings(slots)
		ordered := append([]string(nil), slots...)
		from, to := sort.SearchStrings(slots, in.Code), sort.SearchStrings(slots, in.Text)
		if from < to {
			copy(ordered[from:to], ordered[from+1:to+1])
		} else {
			copy(ordered[to+1:from+1], ordered[to:from])
		}
		ordered[to] = in.Code
		next := make(map[string]string, len(slots))
		for i, source := range ordered {
			next[slots[i]] = assets[source]
		}
		reordered, err := json.Marshal(next)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE developer_projects SET services_revision=services_revision+1,assets=assets || $2::jsonb,updated_at=now() WHERE game=$1`, in.Game, reordered)
		return err
	case "discardCover":
		// Restore only the cover from the accepted snapshot, never the entire
		// listing. A missing cover on a bundled game inherits the Store art.
		// An accepted removal is different: preserve its explicit marker.
		var game string
		err = tx.QueryRowContext(ctx, `WITH accepted AS (
		  SELECT p.game,baseline.assets->'cover' AS cover,
		    coalesce('cover'=ANY(baseline.removed_assets),false) AS removed
		  FROM developer_projects p `+listingBaselineJoin+` WHERE p.game=$1 AND p.owner_id=$2
		)
		UPDATE developer_projects p SET services_revision=p.services_revision+1,updated_at=now(),
		 assets=CASE WHEN a.cover IS NULL THEN p.assets-'cover'
		              ELSE jsonb_set(p.assets,'{cover}',a.cover) END,
		 listing_removed_assets=CASE WHEN a.cover IS NULL AND a.removed
		   THEN array_append(array_remove(p.listing_removed_assets,'cover'),'cover')
		   ELSE array_remove(p.listing_removed_assets,'cover') END
		FROM accepted a WHERE p.game=a.game AND p.owner_id=$2 AND p.services_revision=$3
		 AND (p.assets->'cover' IS DISTINCT FROM a.cover OR
		     ('cover'=ANY(p.listing_removed_assets)) <> (a.cover IS NULL AND a.removed))
		RETURNING p.game`, in.Game, uid, in.Cursor).Scan(&game)
		if err == sql.ErrNoRows {
			return errConflict
		}
	case "removeAsset":
		if !assetSlot.MatchString(in.Code) {
			return errConflict
		}
		var game string
		err = tx.QueryRowContext(ctx, `UPDATE developer_projects SET services_revision=services_revision+1,assets=CASE WHEN $3 IN ('cover','icon') THEN assets-$3::text ELSE
		 (assets-ARRAY['screen1','screen2','screen3','screen4','screen5','screen6']) ||
		 coalesce((SELECT jsonb_object_agg('screen'||position,value) FROM (
		  SELECT row_number() OVER (ORDER BY key) AS position,value FROM jsonb_each(assets)
		   WHERE key ~ '^screen[1-6]$' AND key<>$3
		 ) remaining),'{}'::jsonb) END,
		 listing_removed_assets=CASE WHEN $3 IN ('cover','icon') AND NOT $3::text=ANY(listing_removed_assets)
		   THEN array_append(listing_removed_assets,$3::text) ELSE listing_removed_assets END
		 WHERE game=$1 AND owner_id=$2 RETURNING game`, in.Game, uid, in.Code).Scan(&game)
	case "submit":
		if !buildHash.MatchString(in.Code) {
			return errConflict
		}
		if err := requireCurrentBuildSDK(ctx, tx, `SELECT b.compatibility->>'sdk_version' FROM developer_builds b
		 JOIN developer_projects p ON p.game=b.project WHERE p.game=$1 AND p.owner_id=$2 AND b.release_digest=$3 LIMIT 1`,
			in.Game, uid, in.Code); err != nil {
			return err
		}
		var owned bool
		if err := tx.QueryRowContext(ctx, `SELECT true FROM developer_projects WHERE game=$1 AND owner_id=$2 FOR UPDATE`, in.Game, uid).Scan(&owned); err != nil {
			return err
		}
		var id int64
		err = tx.QueryRowContext(ctx, `INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets,genre)
		 SELECT p.game,b.source_digest,p.title,p.description,p.title_en,p.description_en,p.assets,p.genre
		  FROM developer_projects p JOIN developer_releases b ON b.project=p.game
		 WHERE p.game=$1 AND p.owner_id=$2 AND b.source_digest=$3 AND b.version>$4 AND p.genre IS NOT NULL
		  AND EXISTS(SELECT FROM developer_builds built WHERE built.project=b.project AND built.source_digest=b.source_digest)
		  AND NOT EXISTS(SELECT FROM developer_release_targets t WHERE t.project=b.project AND t.version=b.version AND t.status IN ('queued','building'))
		  AND (SELECT count(DISTINCT value) FROM jsonb_each_text(p.assets)
		       WHERE key ~ '^screen[1-6]$')>=2 AND NOT EXISTS(
		  SELECT FROM developer_submissions s JOIN developer_builds old ON old.project=s.project AND old.release_digest=s.sha512
		  WHERE s.project=p.game AND s.status='published' AND old.version>=b.version) RETURNING id`,
			in.Game, uid, in.Code, legacyVersion(in.Game)).Scan(&id)
		if err == sql.ErrNoRows {
			return errConflict
		}
		if err == nil {
			err = freezeAchievementReview(ctx, tx, id, in.Game)
		}

	case "submitListing":
		// Freeze the saved draft, not a local form or a later SDK edit.
		var id int64
		err = tx.QueryRowContext(ctx, `INSERT INTO developer_submissions(project,listing_only,title,description,title_en,description_en,assets,removed_assets,genre)
		 SELECT p.game,true,p.title,draft.uk,p.title_en,draft.en,p.assets,p.listing_removed_assets,p.genre
		  FROM developer_projects p `+listingBaselineJoin+` CROSS JOIN (SELECT $5::jsonb AS legacy) initial `+listingDiffJoin+`
		  WHERE p.game=$1 AND p.owner_id=$2 AND p.services_revision=$3 AND p.genre IS NOT NULL
		   AND ($4::integer>0 OR EXISTS(SELECT FROM developer_submissions released
		    WHERE released.project=p.game AND NOT released.listing_only AND released.status='published'))
		   AND ((SELECT count(*) FROM jsonb_each_text(p.assets) WHERE key ~ '^screen[1-6]$')=0
		    OR (SELECT count(DISTINCT value) FROM jsonb_each_text(p.assets) WHERE key ~ '^screen[1-6]$')>=2
		       AND (SELECT count(DISTINCT value) FROM jsonb_each_text(p.assets) WHERE key ~ '^screen[1-6]$')
		         =(SELECT count(*) FROM jsonb_each_text(p.assets) WHERE key ~ '^screen[1-6]$'))
		   AND (`+listingHasChanges+`) RETURNING id`,
			in.Game, uid, in.Cursor, legacyVersion(in.Game), legacyListingBaseline(in.Game)).Scan(&id)
		if err == sql.ErrNoRows {
			return errConflict
		}
	case "approveListing":
		if !out.Reviewer {
			return errDenied
		}
		var id int64
		err = tx.QueryRowContext(ctx, `UPDATE developer_submissions SET status='approved',reviewer_id=$2,decided_at=now()
		 WHERE id=$1 AND listing_only AND status='review' RETURNING id`, in.Job, uid).Scan(&id)
		if err == sql.ErrNoRows {
			return errConflict
		}
	case "queue":
		if !out.Reviewer {
			return errDenied
		}
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(json_agg(s ORDER BY s.id),'[]') FROM
		 (SELECT s.id,s.project,s.sha512,s.listing_only,s.title,s.description,s.title_en,s.description_en,s.assets,s.status,s.dispatch_at,s.workflow_run,s.workflow_failed,s.removed_assets,s.genre,
		  b.version,b.builds,a.nick
		  FROM developer_submissions s JOIN developer_projects p ON p.game=s.project
		  LEFT JOIN LATERAL (SELECT max(b.version) AS version,json_agg(json_build_object('sha512',b.sha512,'release_digest',b.release_digest,'target',b.target,
		    'bytes',b.bytes,'architectures',b.architectures,'policy',b.policy,'compatibility',b.compatibility,
		    'package_inspection',b.package_inspection) ORDER BY b.target) AS builds
		   FROM developer_submission_builds f JOIN developer_builds b USING(project,sha512) WHERE f.submission_id=s.id) b ON NOT s.listing_only
		  JOIN accounts a ON a.id=p.owner_id WHERE s.status='review' OR (s.status='approved' AND
		   (NOT s.listing_only OR NOT EXISTS(SELECT FROM developer_submissions newer WHERE newer.project=s.project
		    AND newer.id>s.id AND (newer.status='published' OR newer.listing_only AND newer.status='approved'))))) s`).Scan(&data)
	case "publish":
		if !out.Reviewer {
			return errDenied
		}
		if os.Getenv("ARCLET_ENV") == "development" || !storePublishingConfigured() {
			return errPublishUnavailable
		}
		if err := requireCurrentBuildSDK(ctx, tx, `SELECT b.compatibility->>'sdk_version' FROM developer_submissions s
		 JOIN developer_releases r ON r.project=s.project AND r.source_digest=s.sha512
		 JOIN developer_submission_builds f ON f.submission_id=s.id JOIN developer_builds b ON (b.project,b.sha512)=(f.project,f.sha512)
		 WHERE s.id=$1 AND NOT s.listing_only AND s.status IN ('review','approved') LIMIT 1`, in.Job); err != nil {
			return err
		}
		if err := checkAchievementReview(ctx, tx, in.Job); err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, `UPDATE developer_submissions SET status='approved',reviewer_id=$2,
		 decided_at=coalesce(decided_at,now()),dispatch_at=now(),workflow_failed=false,workflow_run=NULL
		 WHERE id=$1 AND NOT listing_only AND (status='review' OR status='approved' AND
		  (workflow_failed OR workflow_run IS NULL AND dispatch_at<now()-interval '5 minutes'))
		 RETURNING json_strip_nulls(json_build_object('id',id,'game',project,'source_digest',sha512,'title',title,'description',description,'genre',genre,
		  'title_en',title_en,'description_en',description_en,'assets',assets,
		  'version',(SELECT r.version FROM developer_releases r WHERE r.project=developer_submissions.project AND r.source_digest=developer_submissions.sha512),
		  'builds',(SELECT json_object_agg(b.target,json_build_object('sha512',b.sha512,'bytes',b.bytes,'compatibility',b.compatibility) ORDER BY b.target)
		   FROM developer_submission_builds f JOIN developer_builds b ON (b.project,b.sha512)=(f.project,f.sha512) WHERE f.submission_id=developer_submissions.id),'publisher',
		  (SELECT a.nick FROM developer_projects p JOIN accounts a ON a.id=p.owner_id WHERE p.game=developer_submissions.project))),dispatch_at`,
			in.Job, uid).Scan(&data, &out.storeDispatchAt)
		if err == sql.ErrNoRows {
			return errConflict
		}
	case "publishListing":
		if !out.Reviewer {
			return errDenied
		}
		if os.Getenv("ARCLET_ENV") == "development" || !storePublishingConfigured() {
			return errPublishUnavailable
		}
		// Only the latest approved snapshot can be dispatched. The partial
		// unique index also prevents a release and listing dispatch racing.
		err = tx.QueryRowContext(ctx, `UPDATE developer_submissions s SET dispatch_at=now(),workflow_failed=false,workflow_run=NULL
		 WHERE s.id=$1 AND s.listing_only AND s.status='approved' AND (s.dispatch_at IS NULL OR s.workflow_failed
		  OR s.workflow_run IS NULL AND s.dispatch_at<now()-interval '5 minutes')
		 AND NOT EXISTS(SELECT FROM developer_submissions newer WHERE newer.project=s.project AND newer.id>s.id
		  AND (newer.status='published' OR newer.listing_only AND newer.status='approved'))
		 AND NOT EXISTS(SELECT FROM developer_submissions open WHERE open.project=s.project AND open.id<>s.id
		  AND (open.status='review' OR open.status='approved' AND (NOT open.listing_only OR open.dispatch_at IS NOT NULL)))
		 RETURNING json_strip_nulls(json_build_object('kind','listing','id',s.id,'game',s.project,'title',s.title,'description',s.description,'genre',s.genre,
		  'title_en',s.title_en,'description_en',s.description_en,'assets',s.assets,'removed_assets',s.removed_assets)),s.dispatch_at`,
			in.Job).Scan(&data, &out.storeDispatchAt)
		if err == sql.ErrNoRows {
			return errConflict
		}
	case "changes":
		if !out.Reviewer {
			return errDenied
		}
		if in.Job < 1 || len(description) == 0 || len(description) > 2000 || strings.ContainsRune(description, 0) {
			return errConflict
		}
		var id int64
		err = tx.QueryRowContext(ctx, `UPDATE developer_submissions SET status='changes',reviewer_id=$2,
		 comment=$3,decided_at=now() WHERE id=$1 AND status='review' RETURNING id`, in.Job, uid, description).Scan(&id)
	default:
		return errDenied
	}
	out.Developer = json.RawMessage(data)
	return err
}

func legacyGame(game string) bool {
	switch game {
	case "store", "j2me", "ardubreakout", "arduventure":
		return true
	default:
		return false
	}
}

func legacyVersion(game string) int {
	switch game {
	case "ardubreakout":
		return 0x000100
	case "arduventure":
		return 0x010001
	default:
		return 0
	}
}

type developerPackage struct {
	policy        uint32
	version       int
	arches        string
	compatibility *buildCompatibility
	inspection    *packageInspection
}

// Check the immutable header and native segment ranges before accepting a
// package. This does not establish trust to run it on a release console.
func inspectDeveloperPackage(game string, blob []byte) (developerPackage, error) {
	var p developerPackage
	const header, manifest, segment = 28, abiManifestBytes, 32
	if len(blob) < header || string(blob[:4]) != "ACL0" || int(le.Uint16(blob[6:])) != header {
		return p, errConflict
	}
	if le.Uint16(blob[4:]) != abiPackageFormat {
		return p, preReleasePackage
	}
	offset, size := int(le.Uint32(blob[8:])), int(le.Uint32(blob[12:]))
	table, count := int(le.Uint32(blob[16:])), int(le.Uint32(blob[20:]))
	if offset != header || size != manifest || table != offset+size || count < 1 || count > 4 ||
		table+count*segment > len(blob) {
		return p, errConflict
	}
	meta := blob[offset:table]
	if string(meta[:4]) != "ARCM" || le.Uint16(meta[4:]) != abiPackageFormat || le.Uint16(meta[6:]) != manifest ||
		string(bytes.TrimRight(meta[abiIDAt:abiIDAt+28], "\x00")) != game || le.Uint32(meta[12:]) != 0 ||
		le.Uint32(meta[8:]) > 0xffffff || meta[abiInterfaceCountAt] > abiMaxInterfaces {
		return p, errConflict
	}
	author := string(bytes.TrimRight(meta[abiAuthorAt:abiAuthorAt+32], "\x00"))
	if game == "ardubreakout" && author != "Arduboy" || game == "arduventure" && author != "TEAM a.r.g." {
		return p, errConflict
	}
	p.version = int(le.Uint32(meta[8:]))
	end := table + count*segment
	var arches []string
	seen := make(map[uint16]bool)
	var abi uint32
	for i := 0; i < count; i++ {
		s := blob[table+i*segment:]
		arch := le.Uint16(s)
		start := int(le.Uint32(s[8:]))
		text := int(le.Uint32(s[12:]))
		data := int(le.Uint32(s[16:]))
		entry := int(le.Uint32(s[24:]))
		relocations := int(le.Uint32(s[28:]))
		if seen[arch] || start != end || text == 0 || text+data+4*relocations > len(blob)-start {
			return p, errConflict
		}
		seen[arch] = true
		if arch != 128 {
			current := le.Uint32(s[4:])
			if entry >= text || len(arches) > 0 && abi != current {
				return p, errConflict
			}
			abi = current
		}
		switch arch {
		case 1:
			arches = append(arches, "ESP32")
		case 2:
			arches = append(arches, "ESP32-S3")
		case 3:
			arches = append(arches, "RISC-V")
		case 128:
			if text > 65536 || data != 0 || le.Uint32(s[20:]) != 0 || entry != 0 || relocations != 0 || text < 8 ||
				string(blob[start:start+8]) != "\x00asm\x01\x00\x00\x00" {
				return p, errConflict
			}
		default:
			return p, errConflict
		}
		end = (start + text + data + 4*relocations + 3) &^ 3
		if end > len(blob) {
			return p, errConflict
		}
	}
	flags := le.Uint32(blob[24:])
	if flags != 0 {
		capacity := byte(flags >> 8)
		if !manifestLists(meta, abiInterfaceOnline) || flags&0xffff00f8 != 0x53010000 || capacity < 1 || capacity > 32 || flags&6 == 0 || (flags&4 != 0) != seen[128] {
			return p, errConflict
		}
		p.policy = flags
	}
	compat, err := readBuildCompatibility(blob, end, meta, abi)
	if err != nil {
		return p, err
	}
	p.compatibility = compat
	if len(arches) == 0 {
		return p, errConflict
	}
	p.arches = strings.Join(arches, ", ")
	if seen[128] {
		p.arches += " + WASM"
	}
	return p, nil
}
