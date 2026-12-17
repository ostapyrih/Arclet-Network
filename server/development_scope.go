package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"os"
	"time"
)

// Development hosts need a separately pinned PUBLIC key for AT28 permits.
// A build digest is not a credential: require an authenticated device session
// from this deployment, scope every operation, and verify current membership.
// No Create/Join, UDP tickets or OS backups on this narrow transport.
func developmentScope(ctx context.Context, tx *sql.Tx, uid int64, in request) error {
	_, err := developmentScopeExpiry(ctx, tx, uid, in)
	return err
}

func developmentScopeExpiry(ctx context.Context, tx *sql.Tx, uid int64, in request) (time.Time, error) {
	return developmentScopeCheck(ctx, tx, uid, in, false)
}

// Hold registration, permit, policy, ownership and tester rows until commit
// on transactional Cloud Data writes. Other consumers are unchanged.
func developmentScopeCheck(ctx context.Context, tx *sql.Tx, uid int64, in request, lock bool) (time.Time, error) {
	if os.Getenv("ARCLET_ENV") != "development" || in.Device == "" || in.Version == nil || *in.Version < 0 || *in.Version > 0xffffff || !projectID.MatchString(in.Game) || len(in.Game) > 32 || !buildHash.MatchString(in.ServiceBuild) {
		return time.Time{}, errDenied
	}
	key, err := hex.DecodeString(os.Getenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY"))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return time.Time{}, errDenied
	}
	var permit []byte
	var start, end time.Time
	testerLock, scopeLock := "", ""
	if lock {
		testerLock = " FOR SHARE OF t"
		scopeLock = " FOR SHARE OF d,p,b,s"
	}
	err = tx.QueryRowContext(ctx, `SELECT b.test_permit,b.test_signed_at,b.test_expires_at
 FROM development_modules d
 JOIN developer_projects p ON p.game=d.game
 JOIN developer_builds b ON b.project=d.game AND b.sha512=d.sha512 AND b.version=d.version
 JOIN session_policy s ON s.game=d.game AND s.version=d.version
 WHERE d.game=$1 AND d.version=$2 AND d.sha512=$3
 AND (p.owner_id=$4 OR (b.test_shared AND EXISTS(SELECT FROM developer_testers t WHERE t.project=d.game AND t.account_id=$4`+testerLock+`)))
 AND (`+testPermitLive+`)`+scopeLock, in.Game, *in.Version, in.ServiceBuild, uid).Scan(&permit, &start, &end)
	if err == sql.ErrNoRows {
		return time.Time{}, errDenied
	}
	if err != nil {
		return time.Time{}, err
	}
	return verifyScopedPermit(key, in.Game, in.ServiceBuild, permit, start, end)
}

func verifyScopedPermit(key ed25519.PublicKey, project, hash string, permit []byte, start, end time.Time) (time.Time, error) {
	if len(key) != ed25519.PublicKeySize {
		return time.Time{}, errDenied
	}
	var game [32]byte
	copy(game[:], project)
	if len(permit) != 180 || string(permit[:4]) != "AT28" || !equal(game[:], permit[84:116]) ||
		hex.EncodeToString(permit[20:84]) != hash ||
		le.Uint64(permit[4:12]) != uint64(start.Unix()) || le.Uint64(permit[12:20]) != uint64(end.Unix()) ||
		!start.Equal(start.Truncate(time.Second)) || !end.Equal(end.Truncate(time.Second)) ||
		!end.After(start) || end.Sub(start) > testBuildLifetime ||
		!ed25519.Verify(key, permit[:116], permit[116:]) {
		return time.Time{}, errDenied
	}
	return end, nil
}

// Called inside the same authenticated transaction as each operation.
// Preflight is informational, never a reusable bearer token.
func developmentRequest(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if err := developmentScope(ctx, tx, uid, in); err != nil {
		return err
	}
	return developmentOperation(ctx, tx, uid, in, out)
}

func developmentOperation(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if in.serviceOp == "preflight" && in.Action == "" {
		*out = result{Environment: "development", ServiceBuild: in.ServiceBuild}
		return nil
	}
	if in.serviceOp == "lobby" {
		switch in.Action {
		case "dataRead", "dataWrite", "dataList", "dataDelete", "gameRPC":
			return gameData(ctx, tx, uid, in, out)
		}
	}
	return errDenied
}
