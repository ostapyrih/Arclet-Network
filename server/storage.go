package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
)

// Each deployment has its own database. Only the authenticated account may
// write player collections. The reserved RPC collection is server-write only.
func gameData(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if in.Device == "" || in.Version == nil || !gameID.MatchString(in.Game) || in.Text == "" || !sessionName.MatchString(in.Text) || !sessionName.MatchString(in.Detail) || in.Cursor < 0 || in.Job < 0 {
		return errConflict
	}
	var wasm bool
	if err := tx.QueryRowContext(ctx, "SELECT wasm FROM session_policy WHERE game=$1 AND version=$2", in.Game, *in.Version).Scan(&wasm); err != nil {
		return errConflict
	}
	data, err := hex.DecodeString(in.Operation)
	if err != nil || len(data) > 128 {
		return errConflict
	}
	if in.Action == "gameRPC" {
		if !wasm || !sessionName.MatchString(in.Code) || len(in.Code) < 8 || len(in.Code) > 12 || len(data) > 64 {
			return errConflict
		}
		return rpc(ctx, tx, uid, in, data, out)
	}
	owner := uid
	if in.Nick != "" {
		if err := tx.QueryRowContext(ctx, "SELECT id FROM accounts WHERE lower(nick)=lower($1)", in.Nick).Scan(&owner); err != nil {
			return errConflict
		}
	}
	if in.Action == "dataList" {
		rows, err := tx.QueryContext(ctx, `SELECT key,revision FROM game_records WHERE game=$1 AND owner_id=$2 AND collection=$3
 AND (owner_id=$4 OR public) AND revision>$5 ORDER BY revision LIMIT 5`, in.Game, owner, in.Text, uid, in.Cursor)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var i socialItem
			if err = rows.Scan(&i.Text, &i.ID); err != nil {
				return err
			}
			if len(out.Items) == 4 {
				out.Next = out.Items[3].ID
				break
			}
			out.Items = append(out.Items, i)
		}
		out.cost.reads++
		return rows.Err()
	}
	if in.Detail == "" {
		return errConflict
	}
	if in.Action == "dataRead" {
		var value []byte
		err = tx.QueryRowContext(ctx, `SELECT value,revision FROM game_records WHERE game=$1 AND owner_id=$2 AND collection=$3 AND key=$4 AND (owner_id=$5 OR public)`, in.Game, owner, in.Text, in.Detail, uid).Scan(&value, &out.Next)
		if err == sql.ErrNoRows {
			return errConflict
		}
		out.Value = hex.EncodeToString(value)
		out.cost.reads++
		return err
	}
	if owner != uid || in.Text == "rpc" {
		return errDenied
	}
	switch in.Action {
	case "dataDelete":
		res, e := tx.ExecContext(ctx, "DELETE FROM game_records WHERE game=$1 AND owner_id=$2 AND collection=$3 AND key=$4 AND revision=$5", in.Game, uid, in.Text, in.Detail, in.Job)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errConflict
		}
	case "dataWrite":
		if in.Job == 0 {
			var count int
			if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM game_records WHERE game=$1 AND owner_id=$2", in.Game, uid).Scan(&count); err != nil {
				return err
			}
			if count >= 512 {
				return errConflict
			}
			err = tx.QueryRowContext(ctx, "INSERT INTO game_records(game,owner_id,collection,key,public,value) VALUES($1,$2,$3,$4,$5,$6) RETURNING revision", in.Game, uid, in.Text, in.Detail, in.Public, data).Scan(&out.Next)
		} else {
			err = tx.QueryRowContext(ctx, "UPDATE game_records SET public=$5,value=$6,revision=nextval('game_revision') WHERE game=$1 AND owner_id=$2 AND collection=$3 AND key=$4 AND revision=$7 RETURNING revision", in.Game, uid, in.Text, in.Detail, in.Public, data, in.Job).Scan(&out.Next)
		}
		if err == sql.ErrNoRows {
			return errConflict
		}
	default:
		return errConflict
	}
	out.cost.writes++
	return err
}

// A handler can atomically replace its own account-scoped state. The same
// transaction records the reply so retrying a lost response cannot apply twice.
func rpc(ctx context.Context, tx *sql.Tx, uid int64, in request, data []byte, out *result) error {
	key := digest(fmt.Sprintf("%d/%s/%x", *in.Version, in.Text, data))
	var old, answer []byte
	if _, err := tx.ExecContext(ctx, "DELETE FROM rpc_receipts WHERE game=$1 AND owner_id=$2 AND created<now()-interval '24 hours'", in.Game, uid); err != nil {
		return err
	}
	err := tx.QueryRowContext(ctx, "SELECT fingerprint,response FROM rpc_receipts WHERE game=$1 AND owner_id=$2 AND nonce=$3", in.Game, uid, in.Code).Scan(&old, &answer)
	if err == nil {
		if !equal(old, key) {
			return errConflict
		}
		out.Value = hex.EncodeToString(answer)
		return nil
	}
	if err != sql.ErrNoRows {
		return err
	}
	var n int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM rpc_receipts WHERE game=$1 AND owner_id=$2", in.Game, uid).Scan(&n); err != nil {
		return err
	}
	if n >= 4096 {
		return errConflict
	}
	var code, stored []byte
	if err = tx.QueryRowContext(ctx, "SELECT wasm FROM match_modules WHERE game=$1 AND version=$2", in.Game, *in.Version).Scan(&code); err != nil {
		return errConflict
	}
	shared := strings.HasPrefix(in.Text, "shared_")
	if shared {
		// Serialize even the first invocation before a shared row exists.
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", in.Game); err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, "SELECT value FROM shared_rpc WHERE game=$1 AND method=$2", in.Game, in.Text).Scan(&stored)
	} else {
		err = tx.QueryRowContext(ctx, "SELECT value FROM game_records WHERE game=$1 AND owner_id=$2 AND collection='rpc' AND key=$3", in.Game, uid, in.Text).Scan(&stored)
	}
	if err == sql.ErrNoRows {
		if shared {
			err = tx.QueryRowContext(ctx, "SELECT count(*) FROM shared_rpc WHERE game=$1", in.Game).Scan(&n)
		} else {
			err = tx.QueryRowContext(ctx, "SELECT count(*) FROM game_records WHERE game=$1 AND owner_id=$2", in.Game, uid).Scan(&n)
		}
		if n >= 512 {
			return errConflict
		}
	}
	if err != nil {
		return err
	}
	v, err := newVM(code)
	if err != nil {
		return errConflict
	}
	defer v.close()
	f := v.module.ExportedFunction("arc_rpc")
	if f == nil {
		return errConflict
	}
	var input [230]byte
	le.PutUint64(input[:8], uint64(uid))
	copy(input[8:33], in.Text)
	input[33] = byte(len(data))
	input[34] = byte(len(stored))
	copy(input[35:99], data)
	copy(input[99:], stored)
	if !v.module.Memory().Write(v.ptr, input[:]) {
		return invalidModule
	}
	result, cost, err := execute(context.Background(), f)
	if err != nil || len(result) != 1 || result[0] > 128 {
		reportFailure(in.Game, *in.Version, "rpc")
		log.Printf("RPC failed game=%s version=%d function=%s", in.Game, *in.Version, in.Text)
		return errConflict
	}
	answer, ok := v.module.Memory().Read(v.ptr, uint32(result[0]))
	if !ok {
		return invalidModule
	}
	if shared {
		_, err = tx.ExecContext(ctx, "INSERT INTO shared_rpc VALUES($1,$2,$3) ON CONFLICT(game,method) DO UPDATE SET value=excluded.value", in.Game, in.Text, answer)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO game_records(game,owner_id,collection,key,public,value)
 VALUES($1,$2,'rpc',$3,false,$4) ON CONFLICT(game,owner_id,collection,key)
 DO UPDATE SET value=excluded.value,revision=nextval('game_revision')`, in.Game, uid, in.Text, answer)
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO rpc_receipts(game,owner_id,nonce,fingerprint,response) VALUES($1,$2,$3,$4,$5)", in.Game, uid, in.Code, key, answer)
	out.Value = hex.EncodeToString(answer)
	out.cost = consumption{calls: 1, cpu: int64(cost), reads: 1, writes: 1}
	return err
}
