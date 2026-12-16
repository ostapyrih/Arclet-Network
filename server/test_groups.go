package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const testGroupLimit = 32

var errTesterCapacity = errors.New("test group has no free seats")
var errTesterInvite = errors.New("tester invite is invalid, expired or no longer available")

const liveTesterInvite = "revoked_at IS NULL AND redeemed_at IS NULL AND expires_at>statement_timestamp()"

const testerGroupView = `(
 SELECT json_build_object('limit',$5::int,'members',members.n,'used',members.n+links.n,'invites',links.invites)
 FROM (SELECT count(*) n FROM developer_testers WHERE project=p.game) members
 CROSS JOIN LATERAL (
  SELECT count(*) n,coalesce(json_agg(json_build_object(
   'id',i.id,'expires_at',to_char(i.expires_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"'))
   ORDER BY i.id DESC),'[]') AS invites
  FROM developer_test_invites i WHERE i.project=p.game AND ` + liveTesterInvite + `
 ) links)`

// All group writes lock the project row first. Subsequent statements see a
// fresh Read Committed snapshot and check expiration after any lock wait.
func lockTestGroup(ctx context.Context, tx *sql.Tx, game string) (int64, error) {
	var owner int64
	err := tx.QueryRowContext(ctx, `SELECT owner_id FROM developer_projects WHERE game=$1 FOR UPDATE`, game).Scan(&owner)
	return owner, err
}

func testGroupCounts(ctx context.Context, tx *sql.Tx, game string, uid int64) (member bool, members, reservations int, err error) {
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM developer_testers WHERE project=$1 AND account_id=$2),
 (SELECT count(*) FROM developer_testers WHERE project=$1),
 (SELECT count(*) FROM developer_test_invites WHERE project=$1 AND `+liveTesterInvite+`)`, game, uid).
		Scan(&member, &members, &reservations)
	return
}

func editTestGroup(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if in.Action == "acceptInvite" {
		return acceptTesterInvite(ctx, tx, uid, in, out)
	}
	if !projectID.MatchString(in.Game) {
		return errConflict
	}
	owner, err := lockTestGroup(ctx, tx, in.Game)
	if err != nil {
		return err
	}
	if owner != uid {
		return errDenied
	}
	switch in.Action {
	case "invite", "uninvite":
		nick := strings.TrimSpace(in.Text)
		if !nickRE.MatchString(nick) {
			return errConflict
		}
		var tester int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM accounts WHERE lower(nick)=lower($1) AND id<>$2`, nick, uid).Scan(&tester); err != nil {
			return err
		}
		if in.Action == "uninvite" {
			if _, err = tx.ExecContext(ctx, `DELETE FROM developer_testers WHERE project=$1 AND account_id=$2`, in.Game, tester); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `UPDATE commands q SET state='cancelled' WHERE game=$1 AND requester=$2
 AND operation='test' AND state IN ('queued','running') AND NOT `+buildTestAccess("q.game", "$2", "q.build_hash"), in.Game, tester)
			return err
		}
		member, members, reservations, err := testGroupCounts(ctx, tx, in.Game, tester)
		if err != nil || member {
			return err
		}
		if members+reservations >= testGroupLimit {
			return errTesterCapacity
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO developer_testers(project,account_id) VALUES($1,$2)`, in.Game, tester)
		return err
	case "createInvite":
		_, members, reservations, err := testGroupCounts(ctx, tx, in.Game, uid)
		if err != nil {
			return err
		}
		if members+reservations >= testGroupLimit {
			return errTesterCapacity
		}
		token := secret(32)
		var invite struct {
			ID        int64  `json:"id"`
			Token     string `json:"token"`
			ExpiresAt string `json:"expires_at"`
		}
		var expires time.Time
		if err := tx.QueryRowContext(ctx, `INSERT INTO developer_test_invites(project,token_hash,expires_at)
 VALUES($1,$2,statement_timestamp()+interval '168 hours') RETURNING id,expires_at`,
			in.Game, digest(token)).Scan(&invite.ID, &expires); err != nil {
			return err
		}
		invite.Token, invite.ExpiresAt = token, expires.UTC().Format(time.RFC3339)
		out.Developer, err = json.Marshal(invite)
		return err
	case "revokeInvite":
		if in.Job < 1 {
			return errConflict
		}
		_, err := tx.ExecContext(ctx, `UPDATE developer_test_invites SET revoked_at=statement_timestamp()
 WHERE project=$1 AND id=$2 AND `+liveTesterInvite, in.Game, in.Job)
		return err
	case "publishTestBuild":
		if !buildHash.MatchString(in.Code) {
			return errConflict
		}
		// A retry after Store release of an already shared build is harmless.
		var shared bool
		return tx.QueryRowContext(ctx, `UPDATE developer_builds b SET test_shared=true
 WHERE b.project=$1 AND b.sha512=$2 AND (b.test_shared OR NOT (`+storeReleasedBuild+`))
 RETURNING test_shared`, in.Game, in.Code).Scan(&shared)
	}
	return errDenied
}

func acceptTesterInvite(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if in.Game != "" || !keyRE.MatchString(in.Code) {
		return errTesterInvite
	}
	tokenHash := digest(in.Code)
	var game string
	if err := tx.QueryRowContext(ctx, `SELECT project FROM developer_test_invites WHERE token_hash=$1`, tokenHash).Scan(&game); err != nil {
		if err == sql.ErrNoRows {
			return errTesterInvite
		}
		return err
	}
	owner, err := lockTestGroup(ctx, tx, game)
	if err != nil {
		return err
	}
	if owner == uid {
		return errTesterInvite
	}
	var valid, used, sameRecipient bool
	if err := tx.QueryRowContext(ctx, `SELECT revoked_at IS NULL AND expires_at>statement_timestamp(),
 redeemed_at IS NOT NULL,coalesce(redeemed_by=$2,false)
 FROM developer_test_invites WHERE token_hash=$1`, tokenHash, uid).Scan(&valid, &used, &sameRecipient); err != nil {
		return err
	}
	member, members, _, err := testGroupCounts(ctx, tx, game, uid)
	if err != nil {
		return err
	}
	if !valid || used && (!sameRecipient || !member) {
		return errTesterInvite
	}
	if !member {
		if members >= testGroupLimit {
			return errTesterCapacity
		}
		// Convert the reserved seat to membership in the same transaction.
		res, err := tx.ExecContext(ctx, `UPDATE developer_test_invites SET redeemed_at=statement_timestamp(),redeemed_by=$2
 WHERE token_hash=$1 AND `+liveTesterInvite, tokenHash, uid)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return errTesterInvite
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO developer_testers(project,account_id) VALUES($1,$2)`, game, uid); err != nil {
			return err
		}
	}
	// A current tester opening another unused link does not consume its seat.
	out.Developer, err = json.Marshal(map[string]string{"game": game})
	return err
}
