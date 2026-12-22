package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
)

// An owner-facing smoke check of this exact Development module. Use a fresh
// sandbox and synthetic caller, pass the fixed health method with empty
// input, and discard the result. It sees no Database or Files.
func probeRuntime(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if os.Getenv("ARCLET_ENV") != "development" || in.Environment != "" && in.Environment != realmDevelopment || in.Device != "" || !projectID.MatchString(in.Game) || in.Version == nil || !buildHash.MatchString(in.Code) {
		return errDenied
	}
	var code []byte
	err := tx.QueryRowContext(ctx, `SELECT m.wasm FROM development_modules d
 JOIN developer_projects p ON p.game=d.game
 JOIN match_modules m ON m.game=d.game AND m.version=d.version
 JOIN session_policy s ON s.game=d.game AND s.version=d.version AND s.wasm
 WHERE d.game=$1 AND d.version=$2 AND d.sha512=$3 AND p.owner_id=$4`, in.Game, *in.Version, in.Code, uid).Scan(&code)
	if err == sql.ErrNoRows {
		return errDenied
	}
	if err != nil {
		return err
	}
	_, _, err = executeCloudModule(ctx, noCloudData{}, code, 1, cloudModuleInvocation{Method: "health"})
	switch {
	case err == nil:
		out.Code = "ok"
	case errors.Is(err, errRuntimeUnavailable):
		out.Code = "module_unavailable"
	case errors.Is(err, invalidModule):
		out.Code = "invalid_module"
	case errors.Is(err, errCallRefused):
		out.Code = "invalid_reply"
	default:
		out.Code = runtimeFailureReason(err)
	}
	return nil
}
