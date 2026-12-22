package main

import (
	"context"
	"database/sql"
)

// removeConsole forgets one installation: every player's session and link, its
// queued commands and its private media. Accounts and their progress stay.
func removeConsole(ctx context.Context, tx *sql.Tx, device []byte) error {
	// Requests from a console lock its session before the console row.
	if _, err := tx.ExecContext(ctx, "SELECT 1 FROM sessions WHERE device=$1 ORDER BY slot FOR UPDATE", device); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "SELECT 1 FROM consoles WHERE device=$1 FOR UPDATE", device); err != nil {
		return err
	}
	for _, stmt := range []string{
		"DELETE FROM sessions WHERE device=$1",
		"DELETE FROM pair_requests WHERE device=$1",
		"DELETE FROM profile_links WHERE device=$1",
		"DELETE FROM commands WHERE device=$1",
		"DELETE FROM consoles WHERE device=$1", // media and storage preference cascade
	} {
		if _, err := tx.ExecContext(ctx, stmt, device); err != nil {
			return err
		}
	}
	return nil
}

// mergeConsoles folds the earlier installations of the same physical console
// into the one that is syncing now. A reset or erased console comes back with a
// new installation key but the same serial. The serial is derived from a value
// the client sends, so it never reaches the consoles of another owner.
func mergeConsoles(ctx context.Context, tx *sql.Tx, device []byte, owner int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT old.device,old.name,old.developer_allowed FROM consoles old JOIN consoles c ON c.serial=old.serial
 WHERE c.device=$1 AND c.owner_id=$2 AND old.owner_id=$2 AND old.device<>c.device AND NOT c.emulator AND NOT old.emulator
 ORDER BY old.number DESC`, device, owner)
	if err != nil {
		return err
	}
	defer rows.Close()
	var old [][]byte
	name, allowed := "", true
	for rows.Next() {
		var key []byte
		var given string
		var trusted bool
		if err := rows.Scan(&key, &given, &trusted); err != nil {
			return err
		}
		old, allowed = append(old, key), allowed && trusted
		if name == "" {
			name = given
		}
	}
	if err := rows.Err(); err != nil || len(old) == 0 {
		return err
	}
	rows.Close()
	for _, key := range old {
		if err := removeConsole(ctx, tx, key); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE consoles SET name=coalesce(nullif(name,''),$2),developer_allowed=developer_allowed AND $3 WHERE device=$1`, device, name, allowed)
	return err
}
