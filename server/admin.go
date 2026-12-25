package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
)

const (
	adminRole    = "admin"    // everything, including who else is staff
	reviewerRole = "reviewer" // the review queue only
)

var errLastAdmin = errors.New("Arclet needs at least one administrator.")

func staffRole(ctx context.Context, tx *sql.Tx, uid int64) (string, error) {
	var role string
	err := tx.QueryRowContext(ctx, "SELECT coalesce((SELECT role FROM staff WHERE account_id=$1),'')", uid).Scan(&role)
	return role, err
}

// adminAction serves the Arclet admin site: the review queue, staff and the log.
// Every change writes its log entry in the same transaction.
func adminAction(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	role, err := staffRole(ctx, tx, uid)
	if err != nil {
		return err
	}
	if role != adminRole && role != reviewerRole {
		return errDenied
	}
	out.Role = role
	if os.Getenv("ARCLET_ENV") == "development" {
		out.Environment = "development"
	}
	switch in.Action {
	case "queue":
		return reviewAction(ctx, tx, uid, in, out)
	case "approveListing", "publish", "publishListing", "changes":
		if err := reviewAction(ctx, tx, uid, in, out); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO staff_log(actor,action,target,detail)
		 SELECT a.nick,$2,s.project,$4 FROM accounts a, developer_submissions s WHERE a.id=$1 AND s.id=$3`,
			uid, in.Action, in.Job, strings.TrimSpace(in.Detail))
		return err
	}
	if role != adminRole {
		return errDenied
	}
	if nodeAction(in.Action) {
		return changeNode(ctx, tx, uid, in, out)
	}
	switch in.Action {
	case "staff":
		return tx.QueryRowContext(ctx, `SELECT coalesce(json_agg(json_build_object('nick',a.nick,'role',s.role,'added_at',s.added_at,'self',a.id=$1)
		  ORDER BY s.role,lower(a.nick)),'[]') FROM staff s JOIN accounts a ON a.id=s.account_id`, uid).Scan(&out.Admin)
	case "setRole":
		return setStaffRole(ctx, tx, uid, in.Nick, in.Text)
	case "log":
		return tx.QueryRowContext(ctx, `SELECT coalesce(json_agg(l ORDER BY l.id DESC),'[]') FROM
		 (SELECT id,at,actor,action,target,detail FROM staff_log WHERE $1=0 OR id<$1 ORDER BY id DESC LIMIT 50) l`, in.Cursor).Scan(&out.Admin)
	}
	return errDenied
}

// setStaffRole gives an account a role; an empty role removes it. actor 0 is the
// operator at the server's own command line.
func setStaffRole(ctx context.Context, tx *sql.Tx, actor int64, nick, role string) error {
	if role != "" && role != adminRole && role != reviewerRole {
		return errConflict
	}
	// Two administrators must not remove each other at the same moment.
	if _, err := tx.ExecContext(ctx, "LOCK TABLE staff IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return err
	}
	var uid int64
	err := tx.QueryRowContext(ctx, "SELECT id,nick FROM accounts WHERE lower(nick)=lower($1)"+notTestPlayer, strings.TrimSpace(nick)).Scan(&uid, &nick)
	if err == sql.ErrNoRows {
		return errStaffAccount
	}
	if err != nil {
		return err
	}
	before, err := staffRole(ctx, tx, uid)
	if err != nil || before == role {
		return err
	}
	if role == "" {
		_, err = tx.ExecContext(ctx, "DELETE FROM staff WHERE account_id=$1", uid)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO staff(account_id,role) VALUES($1,$2)
		 ON CONFLICT(account_id) DO UPDATE SET role=excluded.role,added_at=now()`, uid, role)
	}
	if err != nil {
		return err
	}
	if before == adminRole {
		var admins int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM staff WHERE role='admin'").Scan(&admins); err != nil {
			return err
		}
		if admins == 0 {
			return errLastAdmin
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO staff_log(actor,action,target,detail)
	 VALUES(coalesce((SELECT nick FROM accounts WHERE id=$1),''),'setRole',$2,$3)`, actor, nick, role)
	return err
}

var errStaffAccount = errors.New("There is no Arclet ID with this name.")

// grantAdmin is the only way to the first administrator: `/arclet admin NICK` on the server.
func grantAdmin(ctx context.Context, db *sql.DB, nick string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := setStaffRole(ctx, tx, 0, nick, adminRole); err != nil {
		return fmt.Errorf("%s: %w", nick, err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	log.Print(nick, " is an Arclet administrator")
	return nil
}

func reviewAction(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	var data []byte
	var err error
	switch in.Action {
	case "approveListing":
		var id int64
		err = tx.QueryRowContext(ctx, `UPDATE developer_submissions SET status='approved',reviewer_id=$2,decided_at=now()
		 WHERE id=$1 AND listing_only AND status='review' RETURNING id`, in.Job, uid).Scan(&id)
		if err == sql.ErrNoRows {
			return errConflict
		}
	case "queue":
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
		comment := strings.TrimSpace(in.Detail)
		if in.Job < 1 || len(comment) == 0 || len(comment) > 2000 || strings.ContainsRune(comment, 0) {
			return errConflict
		}
		var id int64
		err = tx.QueryRowContext(ctx, `UPDATE developer_submissions SET status='changes',reviewer_id=$2,
		 comment=$3,decided_at=now() WHERE id=$1 AND status='review' RETURNING id`, in.Job, uid, comment).Scan(&id)
		if err == sql.ErrNoRows {
			return errConflict
		}
	default:
		return errDenied
	}
	out.Admin = json.RawMessage(data)
	return err
}
