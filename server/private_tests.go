package main

import (
	"context"
	"crypto/sha512"
	"database/sql"
	"fmt"
	"os"
)

// Common b alias for listing, download, firmware and Development checks.
const storeReleasedBuild = `b.original_release OR EXISTS(
 SELECT FROM developer_submissions s JOIN developer_submission_builds f ON f.submission_id=s.id
 WHERE f.project=b.project AND f.sha512=b.sha512 AND s.status='published')`
const groupVisibleBuild = `b.test_shared OR ` + storeReleasedBuild
const testPermitLive = `b.test_permit IS NOT NULL AND b.test_signed_at<=statement_timestamp()
 AND b.test_expires_at>statement_timestamp()`
const groupDownloadableBuild = `(b.test_shared AND ` + testPermitLive + `) OR ` + storeReleasedBuild

func buildTestAccess(game, account, hash string) string {
	return privateBuildAccess(game, account, hash, false)
}

func firmwareTestAccess(game, account, hash string) string {
	return privateBuildAccess(game, account, hash, true)
}

func privateBuildAccess(game, account, hash string, requirePermit bool) string {
	permit := ""
	if requirePermit {
		permit = " AND (" + testPermitLive + ")"
	}
	// All SQL fragments passed here are program constants, not input strings.
	return `EXISTS(SELECT FROM developer_builds b JOIN developer_projects p ON p.game=b.project
 WHERE b.project=` + game + ` AND b.sha512=` + hash + permit + ` AND (
 p.owner_id=` + account + ` OR ((` + groupDownloadableBuild + `) AND
 EXISTS(SELECT FROM developer_testers t WHERE t.project=b.project AND t.account_id=` + account + `))
 OR (EXISTS(SELECT FROM developer_reviewers r WHERE r.account_id=` + account + `) AND
 EXISTS(SELECT FROM developer_submissions s JOIN developer_submission_builds f ON f.submission_id=s.id
 WHERE f.project=b.project AND f.sha512=b.sha512 AND s.status IN ('review','approved')))))`
}

var testAccess = buildTestAccess("$1", "$2", "$3")
var testFirmwareAccess = firmwareTestAccess("$1", "$2", "$3")

func queueTest(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if !projectID.MatchString(in.Game) || !buildHash.MatchString(in.Code) {
		return errConflict
	}
	// The author picks a release; its binary depends on the console.
	err := tx.QueryRowContext(ctx, `SELECT b.sha512 FROM developer_builds b JOIN consoles c ON c.number=$3 AND c.owner_id=$4
 WHERE b.project=$1 AND b.release_digest=$2 AND (b.target IS NULL OR b.target=c.target)`, in.Game, in.Code, in.Console, uid).Scan(&in.Code)
	if err == sql.ErrNoRows {
		return errTestTarget
	}
	if err != nil {
		return err
	}
	var authorized, signed bool
	if err := tx.QueryRowContext(ctx, `SELECT `+testAccess+`,EXISTS(SELECT FROM developer_builds b
 WHERE b.project=$1 AND b.sha512=$3 AND (`+testPermitLive+`))`, in.Game, uid, in.Code).Scan(&authorized, &signed); err != nil {
		return err
	}
	if !authorized {
		return errDenied
	}
	if !signed {
		return errTestBuildSigning
	}
	// An unauthorized legacy job must not occupy the console's one active
	// slot for this game when a freshly authorized build is queued.
	if _, err := tx.ExecContext(ctx, `UPDATE commands q SET state='cancelled' FROM consoles c
 WHERE q.device=c.device AND c.number=$4 AND c.owner_id=$2 AND q.game=$1 AND q.requester=$2
 AND q.operation='test' AND q.state IN ('queued','running')
 AND (q.expires<=now() OR NOT `+firmwareTestAccess("q.game", "$2", "q.build_hash")+`) AND `+testFirmwareAccess,
		in.Game, uid, in.Code, in.Console); err != nil {
		return err
	}
	return tx.QueryRowContext(ctx, `INSERT INTO commands(device,requester,game,operation,state,expires,build_hash)
 SELECT c.device,$2,$1,'test','queued',least(now()+interval '30 minutes',b.test_expires_at),$3 FROM consoles c
 JOIN developer_builds b ON b.project=$1 AND b.sha512=$3
 WHERE c.number=$4 AND c.owner_id=$2 AND b.bytes<=2097152 AND `+testFirmwareAccess+` RETURNING id`, in.Game, uid, in.Code, in.Console).Scan(&out.Next)
}
func testPackage(ctx context.Context, tx *sql.Tx, uid int64, device []byte, in request, out *result) error {
	if !in.testLease || !projectID.MatchString(in.Game) || !buildHash.MatchString(in.Code) {
		return errDenied
	}
	var ok bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM commands JOIN consoles USING(device)
 WHERE game=$1 AND requester=$2 AND owner_id=$2 AND build_hash=$3 AND id=$4 AND device=$5
 AND state='running' AND operation='test' AND expires>statement_timestamp()) AND `+testFirmwareAccess, in.Game, uid, in.Code, in.Job, device).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return errDenied
	}
	out.private = true
	return nil
}
func fetchTest(ctx context.Context, game, hash string) ([]byte, error) {
	store := privateBuildStore()
	if store.client == nil {
		return nil, errConflict
	}
	blob, err := store.fetch(ctx, "/contents/builds/"+game+"/"+hash+".arc", 2<<20)
	if err != nil || fmt.Sprintf("%x", sha512.Sum512(blob)) != hash {
		return nil, errConflict
	}
	_, err = inspectDeveloperPackage(game, blob)
	return blob, err
}

// Only the separate development database may register an unpublished module.
// The project owner explicitly selects the immutable package for the version.
func activateTest(ctx context.Context, tx *sql.Tx, uid int64, in request, fetch func(context.Context, string, string) ([]byte, error)) error {
	if os.Getenv("ARCLET_ENV") != "development" || !projectID.MatchString(in.Game) || !buildHash.MatchString(in.Code) {
		return errDenied
	}
	var version int
	var flags uint32
	err := tx.QueryRowContext(ctx, `SELECT version,policy FROM developer_builds b JOIN developer_projects p ON p.game=b.project
 WHERE b.project=$1 AND p.owner_id=$2 AND b.sha512=$3 AND policy<>0 AND bytes<=2097152`, in.Game, uid, in.Code).Scan(&version, &flags)
	if err != nil {
		return err
	}
	blob, err := fetch(ctx, in.Game, in.Code)
	if err != nil || fmt.Sprintf("%x", sha512.Sum512(blob)) != in.Code {
		return errConflict
	}
	pkg, err := inspectDeveloperPackage(in.Game, blob)
	if err != nil || pkg.policy != flags || pkg.version != version {
		return errConflict
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO development_modules VALUES($1,$2,$3)", in.Game, version, in.Code); err != nil {
		return err
	}
	if flags&4 != 0 {
		table := int(le.Uint32(blob[16:]))
		for i := table; i < table+int(le.Uint32(blob[20:]))*32; i += 32 {
			if blob[i] != 128 {
				continue
			}
			start := int(le.Uint32(blob[i+8:]))
			code := blob[start : start+int(le.Uint32(blob[i+12:]))]
			vm, e := newVM(code)
			if e != nil {
				return errConflict
			}
			defer vm.close()
			if _, err = tx.ExecContext(ctx, "INSERT INTO match_modules(game,version,wasm,rpc) VALUES($1,$2,$3,$4)", in.Game, version, code, vm.hasRPC()); err != nil {
				return err
			}
		}
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO session_policy VALUES($1,$2,$3,$4,$5,$6,$7)", in.Game, version, flags>>8&255, flags&1 != 0, flags&2 != 0, flags&4 != 0, false)
	return err
}
func checkDevelopment(ctx context.Context, tx *sql.Tx, uid int64, in request) error {
	if in.Version == nil || os.Getenv("ARCLET_ENV") != "development" {
		return nil
	}
	var denied bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM development_modules d JOIN developer_projects p USING(game)
 JOIN developer_builds b ON b.project=d.game AND b.sha512=d.sha512
 WHERE d.game=$1 AND d.version=$2 AND owner_id<>$3 AND NOT ((`+groupDownloadableBuild+`) AND
 EXISTS(SELECT FROM developer_testers WHERE project=d.game AND account_id=$3)))`, in.Game, *in.Version, uid).Scan(&denied)
	if err != nil {
		return err
	}
	if denied {
		return errDenied
	}
	return nil
}
