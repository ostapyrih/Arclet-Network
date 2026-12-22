package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
)

// The developer behind a test player, or the account itself.
const testPlayerOwner = `SELECT coalesce((SELECT owner_id FROM public.developer_test_players WHERE account_id=$1),$1)`

// A nick that belongs to a test player names nobody to other players.
const notTestPlayer = ` AND NOT EXISTS(SELECT FROM developer_test_players p WHERE p.account_id=accounts.id)`

func isTestPlayer(ctx context.Context, tx *sql.Tx, uid int64) (bool, error) {
	var test bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM public.developer_test_players WHERE account_id=$1)", uid).Scan(&test)
	return test, err
}

// testPlayers signs a virtual console in as Player 1 to 4 of the developer who runs Studio, or
// erases what that player saved. The console's own key stays on the console: Studio sends its hash.
func testPlayers(db *sql.DB) http.Handler {
	var budget limiter
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, ok := sdkAccount(w, r, db)
		if !ok {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		number, err := strconv.Atoi(r.PathValue("number"))
		if err != nil || number < 1 || number > 4 {
			http.NotFound(w, r)
			return
		}
		if !budget.allow(strconv.FormatInt(uid, 10), 120) {
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		var in struct {
			Device string `json:"device"`
			Slot   int    `json:"slot"`
		}
		var device []byte
		if r.Method == http.MethodPost {
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
			dec.DisallowUnknownFields()
			if r.Header.Get("Content-Type") != "application/json" || dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF ||
				!keyRE.MatchString(in.Device) || in.Slot < 0 || in.Slot > 3 {
				http.Error(w, "invalid console", http.StatusBadRequest)
				return
			}
			device, _ = hex.DecodeString(in.Device)
		}
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		defer tx.Rollback()
		var reply map[string]string
		if device == nil {
			err = resetTestPlayer(r.Context(), tx, uid, number)
		} else {
			reply, err = signInTestPlayer(r.Context(), tx, uid, number, device, in.Slot)
		}
		if err == nil {
			err = tx.Commit()
		}
		if errors.Is(err, errDenied) {
			http.Error(w, "This console belongs to another account. Reset it in the Device Manager.", http.StatusConflict)
			return
		}
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if reply == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(reply)
	})
}

func signInTestPlayer(ctx context.Context, tx *sql.Tx, owner int64, number int, device []byte, slot int) (map[string]string, error) {
	// Two consoles may ask for the same new player at once.
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('arclet-test-players:'||$1::text,0))", owner); err != nil {
		return nil, err
	}
	var uid int64
	var nick string
	err := tx.QueryRowContext(ctx, `SELECT a.id,a.nick FROM developer_test_players p JOIN accounts a ON a.id=p.account_id
 WHERE p.owner_id=$1 AND p.number=$2`, owner, number).Scan(&uid, &nick)
	if errors.Is(err, sql.ErrNoRows) {
		// Hashes of values nobody keeps: neither a password nor a recovery key opens this account.
		nick = "Player" + strconv.Itoa(number) + "_" + secret(4)
		err = tx.QueryRowContext(ctx, `INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,$2,$3,$4) RETURNING id`,
			nick, []byte(secret(16)), digest(secret(32)), digest(secret(32))).Scan(&uid)
		if err == nil {
			_, err = tx.ExecContext(ctx, "INSERT INTO developer_test_players(owner_id,number,account_id) VALUES($1,$2,$3)", owner, number, uid)
		}
	}
	if err != nil {
		return nil, err
	}
	var mine bool
	if err = tx.QueryRowContext(ctx, `INSERT INTO consoles(device,owner_id,emulator,developer_mode) VALUES($1,$2,true,true)
 ON CONFLICT(device) DO UPDATE SET emulator=true,developer_mode=true RETURNING owner_id=$2`, device, owner).Scan(&mine); err != nil {
		return nil, err
	}
	var linked bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM profile_links l WHERE l.device=$1 AND l.slot=$2
 AND NOT EXISTS(SELECT FROM developer_test_players p WHERE p.account_id=l.account_id AND p.owner_id=$3))`, device, slot, owner).Scan(&linked); err != nil {
		return nil, err
	}
	if !mine || linked { // never replaces a person's profile
		return nil, errDenied
	}
	for _, table := range []string{"sessions", "profile_links"} {
		if _, err = tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE device=$1 AND (slot=$2 OR account_id=$3)", device, slot, uid); err != nil {
			return nil, err
		}
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO profile_links(device,slot,account_id) VALUES($1,$2,$3)", device, slot, uid); err != nil {
		return nil, err
	}
	token := secret(32)
	_, err = tx.ExecContext(ctx, `INSERT INTO sessions(digest,account_id,device,slot,expires) VALUES($1,$2,$3,$4,now()+interval '1 day')`,
		digest(token), uid, device, slot)
	return map[string]string{"token": token, "nick": nick}, err
}

// The account goes with everything saved under it; the next sign-in starts a new one.
func resetTestPlayer(ctx context.Context, tx *sql.Tx, owner int64, number int) error {
	var uid int64
	err := tx.QueryRowContext(ctx, "SELECT account_id FROM developer_test_players WHERE owner_id=$1 AND number=$2 FOR UPDATE", owner, number).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	for _, q := range []string{"DELETE FROM sessions WHERE account_id=$1", "DELETE FROM profile_links WHERE account_id=$1", "DELETE FROM accounts WHERE id=$1"} {
		if err == nil {
			_, err = tx.ExecContext(ctx, q, uid)
		}
	}
	return err
}
