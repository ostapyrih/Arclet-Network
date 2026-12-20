package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

var errBadStorageTarget = errors.New("invalid storage target")
var errPlacementUnsupported = errors.New("storage placement unavailable")
var errPlacementVolume = errors.New("selected storage is not ready")
var errAlreadyInstalled = errors.New("game is already installed; update it in place")

type insufficientInstallSpace struct{ needed int64 }

func (e *insufficientInstallSpace) Error() string { return fmt.Sprintf("need:%d", e.needed) }

func validStorageTarget(target string) bool { return target == "internal" || target == "sd" }

// The console row is already held by the companion transaction. These checks
// only use a fresh, mounted-volume report and the validated package lower bound.
// Unknown/older snapshots, staging requirements and later races belong to the
// device's authoritative check.
func checkRemotePlacement(ctx context.Context, tx *sql.Tx, device []byte, target *string, game string, importing bool, packageBytes int64) error {
	if target == nil {
		return nil
	}
	if !validStorageTarget(*target) {
		return errBadStorageTarget
	}
	var support, installed bool
	var free sql.NullInt64
	var state sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT placement_v1,games ? $2,
 CASE WHEN seen >= statement_timestamp()-interval '45 seconds'
  AND storage_snapshot->$3::text->>'state'='mounted' THEN (storage_snapshot->$3::text->>'free')::bigint END,
 CASE WHEN seen >= statement_timestamp()-interval '45 seconds' THEN storage_snapshot->$3::text->>'state' END
 FROM consoles WHERE device=$1`, device, game, *target).Scan(&support, &installed, &free, &state); err != nil {
		return err
	}
	if !support {
		return errPlacementUnsupported
	}
	if state.Valid && (state.String == "unavailable" || state.String == "needs_format") {
		return errPlacementVolume
	}
	if installed && !importing {
		return errAlreadyInstalled
	}
	if !installed && free.Valid && packageBytes > free.Int64 {
		return &insufficientInstallSpace{packageBytes - free.Int64}
	}
	return nil
}
