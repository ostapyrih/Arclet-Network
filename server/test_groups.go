package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

const testGroupLimit = 32
const testInviteLimit = 32

var errTesterCapacity = errors.New("test group has no free seats")
var errTestInviteLimit = errors.New("too many active invite links")
var errTesterInvite = errors.New("tester invite is invalid, expired or no longer available")

const liveTesterInvite = "revoked_at IS NULL AND redeemed_at IS NULL AND expires_at IS NULL"

const testerGroupView = `(
 SELECT json_build_object('limit',$5::int,'members',members.n,'used',members.n,'invites',links.invites)
 FROM (SELECT count(*) n FROM developer_testers WHERE project=p.game) members
 CROSS JOIN LATERAL (
  SELECT coalesce(json_agg(json_build_object('id',i.id) ORDER BY i.id DESC),'[]') AS invites
  FROM developer_test_invites i WHERE i.project=p.game AND ` + liveTesterInvite + `
 ) links)`

// All group writes lock the project row first. Subsequent statements see a
// fresh Read Committed snapshot and can see competing redemptions.
func lockTestGroup(ctx context.Context, tx *sql.Tx, game string) (int64, error) {
	var owner int64
	err := tx.QueryRowContext(ctx, `SELECT owner_id FROM developer_projects WHERE game=$1 FOR UPDATE`, game).Scan(&owner)
	return owner, err
}

func testGroupCounts(ctx context.Context, tx *sql.Tx, game string, uid int64) (member bool, members, links int, err error) {
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM developer_testers WHERE project=$1 AND account_id=$2),
 (SELECT count(*) FROM developer_testers WHERE project=$1),
 (SELECT count(*) FROM developer_test_invites WHERE project=$1 AND `+liveTesterInvite+`)`, game, uid).
		Scan(&member, &members, &links)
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
		if err := tx.QueryRowContext(ctx, `SELECT id FROM accounts WHERE lower(nick)=lower($1) AND id<>$2`+notTestPlayer, nick, uid).Scan(&tester); err != nil {
			return err
		}
		if in.Action == "uninvite" {
			if _, err = tx.ExecContext(ctx, `DELETE FROM developer_testers WHERE project=$1 AND account_id=$2`, in.Game, tester); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO developer_test_link_blocks(project,account_id)
 VALUES($1,$2) ON CONFLICT DO NOTHING`, in.Game, tester); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `UPDATE commands q SET state='cancelled' WHERE game=$1 AND requester=$2
 AND operation='test' AND state IN ('queued','running') AND NOT `+buildTestAccess("q.game", "$2", "q.build_hash"), in.Game, tester)
			return err
		}
		member, members, _, err := testGroupCounts(ctx, tx, in.Game, tester)
		if err != nil || member {
			return err
		}
		if members >= testGroupLimit {
			return errTesterCapacity
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO developer_testers(project,account_id) VALUES($1,$2)`, in.Game, tester); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM developer_test_link_blocks WHERE project=$1 AND account_id=$2`, in.Game, tester)
		return err
	case "createInvite":
		_, _, links, err := testGroupCounts(ctx, tx, in.Game, uid)
		if err != nil {
			return err
		}
		if links >= testInviteLimit {
			return errTestInviteLimit
		}
		invite := struct {
			ID    int64  `json:"id"`
			Token string `json:"token"`
		}{Token: secret(32)}
		if err := tx.QueryRowContext(ctx, `INSERT INTO developer_test_invites(project,token_hash)
 VALUES($1,$2) RETURNING id`, in.Game, digest(invite.Token)).Scan(&invite.ID); err != nil {
			return err
		}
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
		var shared int
		err := tx.QueryRowContext(ctx, `WITH shared AS (UPDATE developer_builds b SET test_shared=true
 WHERE b.project=$1 AND b.release_digest=$2 AND NOT (`+storeReleasedBuild+`) AND (`+testPermitLive+`)
 RETURNING 1) SELECT count(*) FROM shared`, in.Game, in.Code).Scan(&shared)
		if err == nil && shared == 0 {
			return errTestBuildSigning
		}
		return err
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
	var valid bool
	if err := tx.QueryRowContext(ctx, `SELECT (`+liveTesterInvite+`) AND NOT EXISTS(
 SELECT FROM developer_test_link_blocks b WHERE b.project=i.project AND b.account_id=$2)
 FROM developer_test_invites i WHERE token_hash=$1`, tokenHash, uid).Scan(&valid); err != nil {
		return err
	}
	if !valid {
		return errTesterInvite
	}
	member, members, _, err := testGroupCounts(ctx, tx, game, uid)
	if err != nil {
		return err
	}
	if !member {
		if members >= testGroupLimit {
			return errTesterCapacity
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO developer_testers(project,account_id) VALUES($1,$2)`, game, uid); err != nil {
			return err
		}
	}
	out.Developer, err = json.Marshal(map[string]string{"game": game})
	return err
}
