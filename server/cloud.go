package main

import (
	"bytes"
	"context"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"io"
	"strconv"
)

const cloudChunk = 4096

// Validate the archive incrementally, without allocating the record payloads.
func readSave(r io.Reader) bool {
	var header [9]byte
	if _, err := io.ReadFull(r, header[:6]); err != nil || string(header[:4]) != "ARCS" {
		return false
	}
	count, length := uint32(header[5]), 2
	switch header[4] {
	case 1: // existing ARCS data
	case 2:
		if _, err := io.ReadFull(r, header[6:]); err != nil {
			return false
		}
		count, length = le.Uint32(header[5:]), 4
	default:
		return false
	}
	seen := map[string]bool{}
	var entry [37]byte
	for i := uint32(0); i < count; i++ {
		if _, err := io.ReadFull(r, entry[:1]); err != nil {
			return false
		}
		n := int(entry[0])
		if n == 0 || n > 32 {
			return false
		}
		if _, err := io.ReadFull(r, entry[1:1+n+length]); err != nil {
			return false
		}
		name := string(entry[1 : n+1])
		if bytes.IndexByte(entry[1:n+1], 0) >= 0 || seen[name] {
			return false
		}
		seen[name] = true
		size := uint32(le.Uint16(entry[n+1:]))
		if length == 4 {
			size = le.Uint32(entry[n+1:])
		}
		if _, err := io.CopyN(io.Discard, r, int64(size)); err != nil {
			return false
		}
	}
	_, err := io.ReadFull(r, entry[:1])
	return err == io.EOF
}

type chunkReader struct {
	rows *sql.Rows
	data []byte
}

func (r *chunkReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		if !r.rows.Next() {
			if err := r.rows.Err(); err != nil {
				return 0, err
			}
			return 0, io.EOF
		}
		if err := r.rows.Scan(&r.data); err != nil {
			return 0, err
		}
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func checkCloudUpload(ctx context.Context, tx *sql.Tx, uid int64, game string, revision int64, expected string) error {
	rows, err := tx.QueryContext(ctx, `SELECT value FROM cloud_save_chunks
		WHERE owner_id=$1 AND game=$2 AND revision=$3 ORDER BY offset_bytes`, uid, game, revision)
	if err != nil {
		return err
	}
	defer rows.Close()
	hash := sha512.New()
	ok := readSave(io.TeeReader(&chunkReader{rows: rows}, hash))
	if err := rows.Err(); err != nil {
		return err
	}
	if !ok || hex.EncodeToString(hash.Sum(nil)) != expected {
		return errConflict
	}
	return nil
}

func cloud(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if in.Device == "" || !gameID.MatchString(in.Game) || in.Job < 0 || in.Cursor < 0 {
		return errConflict
	}
	switch in.Action {
	case "cloudHead":
		err := tx.QueryRowContext(ctx, `SELECT revision,checksum,device||' '||to_char(updated AT TIME ZONE 'UTC','YYYY-MM-DD HH24:MI')
			FROM cloud_saves WHERE owner_id=$1 AND game=$2`, uid, in.Game).Scan(&out.Next, &out.Value, &out.Code)
		if err == sql.ErrNoRows {
			return nil
		}
		out.cost.reads++
		return err
	case "cloudPart":
		if in.Cursor%cloudChunk != 0 {
			return errConflict
		}
		var b []byte
		var size int64
		err := tx.QueryRowContext(ctx, `SELECT s.size_bytes,c.value FROM cloud_saves s
			LEFT JOIN cloud_save_chunks c ON (c.owner_id,c.game,c.revision,c.offset_bytes)=(s.owner_id,s.game,s.revision,$4)
			WHERE s.owner_id=$1 AND s.game=$2 AND s.revision=$3`, uid, in.Game, in.Job, in.Cursor).Scan(&size, &b)
		if err == sql.ErrNoRows || err == nil && (in.Cursor > size || int64(len(b)) != min(cloudChunk, size-in.Cursor)) {
			return errConflict
		}
		out.Value = hex.EncodeToString(b)
		out.cost.reads++
		return err
	case "cloudBegin", "cloudPush", "cloudCommit":
		// Serialise mutations for this account and game, including the first save.
		key := "cloud:" + strconv.FormatInt(uid, 10) + ":" + in.Game
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, key); err != nil {
			return err
		}
		out.cost.writes++
		if in.Action == "cloudBegin" {
			return beginCloudUpload(ctx, tx, uid, in, out)
		}
		return writeCloudUpload(ctx, tx, uid, in, out)
	default:
		return errConflict
	}
}

func beginCloudUpload(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	hash, err := hex.DecodeString(in.Text)
	if err != nil || len(hash) != sha512.Size || in.Cursor < 6 {
		return errConflict
	}
	var current int64
	err = tx.QueryRowContext(ctx, `SELECT revision FROM cloud_saves WHERE owner_id=$1 AND game=$2`, uid, in.Game).Scan(&current)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if current != in.Job {
		return errConflict
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM cloud_save_chunks WHERE owner_id=$1 AND game=$2 AND revision=(
		SELECT revision FROM cloud_save_uploads WHERE owner_id=$1 AND game=$2 AND device=$3)`, uid, in.Game, in.Device); err != nil {
		return err
	}
	return tx.QueryRowContext(ctx, `INSERT INTO cloud_save_uploads(owner_id,game,revision,base_revision,device,checksum,size_bytes)
		VALUES($1,$2,nextval('game_revision'),$3,$4,$5,$6)
		ON CONFLICT(owner_id,game,device) DO UPDATE SET revision=excluded.revision, base_revision=excluded.base_revision,
		checksum=excluded.checksum,size_bytes=excluded.size_bytes,received_bytes=0
		RETURNING revision`, uid, in.Game, current, in.Device, hex.EncodeToString(hash), in.Cursor).Scan(&out.Next)
}

func writeCloudUpload(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	var base, size, received int64
	var hash string
	err := tx.QueryRowContext(ctx, `SELECT base_revision,size_bytes,received_bytes,checksum FROM cloud_save_uploads
		WHERE owner_id=$1 AND game=$2 AND revision=$3 AND device=$4`, uid, in.Game, in.Job, in.Device).Scan(&base, &size, &received, &hash)
	if err == sql.ErrNoRows {
		return errConflict
	}
	if err != nil {
		return err
	}
	if in.Action == "cloudPush" {
		b, err := hex.DecodeString(in.Operation)
		if err != nil || received >= size || in.Cursor != received || int64(len(b)) != min(cloudChunk, size-received) {
			return errConflict
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO cloud_save_chunks VALUES($1,$2,$3,$4,$5)`, uid, in.Game, in.Job, received, b); err != nil {
			return err
		}
		out.Next = received + int64(len(b))
		_, err = tx.ExecContext(ctx, `UPDATE cloud_save_uploads SET received_bytes=$4 WHERE owner_id=$1 AND game=$2 AND device=$3`, uid, in.Game, in.Device, out.Next)
		return err
	}
	if received != size {
		return errConflict
	}
	if err = checkCloudUpload(ctx, tx, uid, in.Game, in.Job, hash); err != nil {
		return err
	}
	device := hex.EncodeToString(digest(in.Device)[:4])
	if base == 0 {
		err = tx.QueryRowContext(ctx, `INSERT INTO cloud_saves(owner_id,game,revision,checksum,device,size_bytes)
			VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING RETURNING revision`, uid, in.Game, in.Job, hash, device, size).Scan(&out.Next)
	} else {
		err = tx.QueryRowContext(ctx, `UPDATE cloud_saves SET revision=$3,checksum=$4,device=$5,size_bytes=$6,updated=now()
			WHERE owner_id=$1 AND game=$2 AND revision=$7 RETURNING revision`, uid, in.Game, in.Job, hash, device, size, base).Scan(&out.Next)
	}
	if err == sql.ErrNoRows {
		return errConflict
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM cloud_save_chunks WHERE owner_id=$1 AND game=$2 AND revision<>$3`, uid, in.Game, in.Job); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM cloud_save_uploads WHERE owner_id=$1 AND game=$2`, uid, in.Game)
	return err
}
