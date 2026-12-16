package main

import (
	"context"
	"database/sql"
	"regexp"
)

type playReport struct {
	Game, Scope, Session string
	Version, Minutes     *int // Absent/null isn't the same as a genuine zero.
}

var playID = regexp.MustCompile("^[0-9a-f]{32}$")

func (p *playReport) valid() bool {
	return p != nil && gameID.MatchString(p.Game) && playID.MatchString(p.Scope) &&
		playID.MatchString(p.Session) && p.Version != nil && *p.Version >= 0 && *p.Version <= 0xffffff &&
		p.Minutes != nil && *p.Minutes >= 0 && *p.Minutes <= 65535
}

// action has locked the authenticated account/session. Neither scope nor
// session ID grants access. Re-check the actual linked account, slot and
// installation; only an ordinary console HOME sync can carry a closed session.
func syncPlayTime(ctx context.Context, tx *sql.Tx, uid int64, device []byte, in request, out *result) error {
	if err := tx.QueryRowContext(ctx, `SELECT CASE WHEN a.presence IN ('invisible','offline')
 THEN 'off' ELSE replace(p.play_scope::text,'-','') END
 FROM profile_links p JOIN accounts a ON a.id=p.account_id
 WHERE p.device=$1 AND p.slot=$2 AND p.account_id=$3`, device, in.Slot, uid).Scan(&out.PlayScope); err != nil {
		return err
	}
	p := in.Play
	if in.Action != "home" || !p.valid() || p.Scope != out.PlayScope {
		return nil // A stale journal must not block inventory or command sync.
	}

	// The device digest and session have fixed lengths. Scope is deliberately
	// outside the key: the same session cannot be retagged after re-linking.
	res, err := tx.ExecContext(ctx, `INSERT INTO play_sessions AS s
 (player,session_hash,scope_hash,game,version,minutes) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(player,session_hash) DO UPDATE SET minutes=greatest(s.minutes,excluded.minutes)
 WHERE s.scope_hash=excluded.scope_hash AND s.game=excluded.game AND s.version=excluded.version`, uid, digest(string(device)+p.Session), digest(p.Scope), p.Game, *p.Version, *p.Minutes)
	if err != nil {
		return err
	}
	accepted, err := res.RowsAffected()
	if err != nil || accepted != 1 {
		return err
	}
	// identity sends out only after tx.Commit; any sync or commit failure
	// discards this response, and the console can safely retry the same ID.
	out.PlayAck = p.Session
	return nil
}
