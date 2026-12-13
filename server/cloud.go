package main

import (
	"bytes"
	"context"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"fmt"
)

// Match the OS ARCS parser and the quota for record payloads, including RMS.
func validSave(b []byte) bool {
	if len(b) < 6 || string(b[:5]) != "ARCS\x01" {
		return false
	}
	count := int(b[5])
	b = b[6:]
	seen := map[string]bool{}
	used := 0
	for i := 0; i < count; i++ {
		if len(b) < 4 {
			return false
		}
		n := int(b[0])
		if n == 0 || n > 32 || len(b) < 3+n {
			return false
		}
		name := b[1 : n+1]
		if bytes.IndexByte(name, 0) >= 0 || seen[string(name)] {
			return false
		}
		seen[string(name)] = true
		size := int(le.Uint16(b[1+n:]))
		used += size
		b = b[3+n:]
		if size > len(b) || used > 4096 {
			return false
		}
		b = b[size:]
	}
	return len(b) == 0
}
func cloud(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if in.Device == "" || !gameID.MatchString(in.Game) || in.Job < 0 {
		return errConflict
	}
	switch in.Action {
	case "cloudHead":
		err := tx.QueryRowContext(ctx, `SELECT revision,checksum,device||' '||to_char(updated AT TIME ZONE 'UTC','YYYY-MM-DD HH24:MI') FROM cloud_saves WHERE owner_id=$1 AND game=$2`, uid, in.Game).Scan(&out.Next, &out.Value, &out.Code)
		if err == sql.ErrNoRows {
			return nil
		}
		out.cost.reads++
		return err
	case "cloudPart":
		if in.Cursor < 0 || in.Cursor >= 13027 {
			return errConflict
		}
		var b []byte
		err := tx.QueryRowContext(ctx, "SELECT substring(value from $4::int for 512) FROM cloud_saves WHERE owner_id=$1 AND game=$2 AND revision=$3", uid, in.Game, in.Job, in.Cursor+1).Scan(&b)
		if err == sql.ErrNoRows {
			return errConflict
		}
		out.Value = hex.EncodeToString(b)
		out.cost.reads++
		return err
	case "cloudPut":
		b, err := hex.DecodeString(in.Operation)
		if err != nil || !validSave(b) || fmt.Sprintf("%x", sha512.Sum512(b)) != in.Text {
			return errConflict
		}
		device := hex.EncodeToString(digest(in.Device)[:4])
		if in.Job == 0 {
			err = tx.QueryRowContext(ctx, "INSERT INTO cloud_saves(owner_id,game,value,checksum,device) VALUES($1,$2,$3,$4,$5) RETURNING revision", uid, in.Game, b, in.Text, device).Scan(&out.Next)
		} else {
			err = tx.QueryRowContext(ctx, "UPDATE cloud_saves SET value=$3,checksum=$4,device=$5,revision=nextval('game_revision'),updated=now() WHERE owner_id=$1 AND game=$2 AND revision=$6 RETURNING revision", uid, in.Game, b, in.Text, device, in.Job).Scan(&out.Next)
		}
		if err == sql.ErrNoRows {
			return errConflict
		}
		out.cost.writes++
		return err
	}
	return errConflict
}
