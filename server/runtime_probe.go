package main

import (
	"context"
	"database/sql"
	"os"
)

// An owner-facing smoke check of this exact Development module. Use a fresh
// sandbox and synthetic caller, pass the fixed health method with empty
// payload/state, and discard the result. Never enter the live RPC storage path.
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
	vm, err := newVM(code)
	if err != nil {
		out.Code = "invalid_module"
		return nil
	}
	defer vm.close()
	if !vm.hasRPC() {
		out.Code = "module_unavailable"
		return nil
	}
	var input [230]byte
	le.PutUint64(input[:8], 1)
	copy(input[8:33], "health")
	if !vm.module.Memory().Write(vm.ptr, input[:]) {
		out.Code = "invalid_module"
		return nil
	}
	result, _, err := execute(ctx, vm.module.ExportedFunction("arc_rpc"))
	if err != nil {
		out.Code = runtimeFailureReason(err)
		return nil
	}
	if len(result) != 1 || result[0] > 128 {
		out.Code = "invalid_reply"
		return nil
	}
	if _, ok := vm.module.Memory().Read(vm.ptr, uint32(result[0])); !ok {
		out.Code = "invalid_reply"
		return nil
	}
	out.Code = "ok"
	return nil
}
