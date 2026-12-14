package main

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

type socialItem struct {
	Online int    `json:"online,omitempty"`
	ID     int64  `json:"id,omitempty"`
	Nick   string `json:"nick,omitempty"`
	State  string `json:"state,omitempty"`
	Status string `json:"status,omitempty"`
	Avatar string `json:"avatar,omitempty"`
	Game   string `json:"game,omitempty"`
	Title  string `json:"title,omitempty"`
	Text   string `json:"text,omitempty"`
	At     string `json:"at,omitempty"`
	Unread int    `json:"unread,omitempty"`
}

var pixels = regexp.MustCompile(`^([0-5]|[0-9a-f]{144})$`)

const pairSQL = "least(sender,recipient)=least($1::bigint,$2::bigint) AND greatest(sender,recipient)=greatest($1::bigint,$2::bigint)"
const visibleStatus = `CASE WHEN a.presence IN ('invisible','offline') THEN 'offline'
 WHEN a.playing<>'' AND a.started>now()-interval '15 minutes' THEN 'playing'
 WHEN a.active_at>now()-interval '90 seconds' THEN a.presence ELSE 'offline' END`
const stamp = `to_char(created AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"')`

func heartbeat(ctx context.Context, tx *sql.Tx, uid int64, home bool, out *result) error {
	return tx.QueryRowContext(ctx, `UPDATE accounts SET active_at=now(),playing=CASE WHEN $2 THEN '' ELSE playing END WHERE id=$1
 RETURNING (SELECT count(*) FROM messages WHERE recipient=$1 AND NOT seen)`, uid, home).Scan(&out.Unread)
}

func social(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if in.Cursor < 0 {
		return errDenied
	}
	if err := heartbeat(ctx, tx, uid, false, out); err != nil {
		return err
	}
	action := in.Action
	// The session transaction already locks this account. Concurrent clients
	// share the same write budget without throttling someone else's chat.
	if action == "send" || action == "invite" || action == "report" || action == "request" {
		var allowed bool
		if err := tx.QueryRowContext(ctx, `INSERT INTO social_budget(account,started,used) VALUES($1,now(),1)
   ON CONFLICT(account) DO UPDATE SET
   used=CASE WHEN social_budget.started<now()-interval '1 minute' THEN 1 ELSE social_budget.used+1 END,
   started=CASE WHEN social_budget.started<now()-interval '1 minute' THEN now() ELSE social_budget.started END
   RETURNING used<=45`, uid).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return errConflict
		}
	}
	value := strings.TrimSpace(in.Text)
	valid := value != "" && len(value) <= 144 && strings.IndexFunc(value, unicode.IsControl) < 0
	switch action {
	case "status":
		switch value {
		case "online", "away", "dnd", "invisible", "offline":
		default:
			return errDenied
		}
		_, err := tx.ExecContext(ctx, "UPDATE accounts SET presence=$2 WHERE id=$1", uid, value)
		return err
	case "avatar":
		if !pixels.MatchString(value) {
			return errDenied
		}
		_, err := tx.ExecContext(ctx, "UPDATE accounts SET avatar=$2 WHERE id=$1", uid, value)
		return err
	case "playEnd":
		if in.Device == "" || in.Job <= 0 || in.Cursor < 0 || in.Cursor > 86400 {
			return errDenied
		}
		_, err := tx.ExecContext(ctx, "UPDATE activity SET seconds=$3 WHERE id=$1 AND player=$2 AND seconds IS NULL AND created>now()-interval '2 days'", in.Job, uid, in.Cursor)
		return err
	case "consoleInstall", "consoleUpdate":
		if in.Device == "" || !gameID.MatchString(value) || in.Version == nil || *in.Version < 0 || *in.Version > 16777215 {
			return errDenied
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO console_downloads(game,version,installs,updates)
 VALUES($1,$2,($3::boolean)::int,(NOT $3::boolean)::int)
 ON CONFLICT(game,version,day) DO UPDATE SET installs=console_downloads.installs+excluded.installs,updates=console_downloads.updates+excluded.updates`, value, *in.Version, in.Action == "consoleInstall")
		return err
	case "play":
		if in.Device == "" || !gameID.MatchString(value) {
			return errDenied
		}
		err := tx.QueryRowContext(ctx, `WITH playing_now AS (UPDATE accounts SET playing=$2,started=now() WHERE id=$1
  AND presence NOT IN ('invisible','offline') RETURNING id)
  INSERT INTO activity(player,game,version,title)
  SELECT id,$2,$3,coalesce((SELECT game_titles->>$2 FROM consoles WHERE device=$4),'')
  FROM playing_now RETURNING id`, uid, value, in.Version, digest(in.Device)).Scan(&out.Next)
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	target := uid
	if in.Nick != "" {
		if !nickRE.MatchString(in.Nick) {
			return errDenied
		}
		if err := tx.QueryRowContext(ctx, "SELECT id FROM accounts WHERE lower(nick)=lower($1)", in.Nick).Scan(&target); err != nil {
			return err
		}
	}
	state := "self"
	if target != uid {
		// Lock the unordered pair before checking permissions, including a first request.
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", pairKey(uid, target)); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT CASE
   WHEN EXISTS(SELECT FROM blocks WHERE actor=$1 AND target=$2) THEN 'blocked'
   WHEN EXISTS(SELECT FROM blocks WHERE actor=$2 AND target=$1) THEN 'hidden'
   ELSE coalesce((SELECT CASE WHEN accepted THEN 'friend' WHEN sender=$1 THEN 'outgoing' ELSE 'incoming' END FROM connections WHERE `+pairSQL+`),'none') END`, uid, target).Scan(&state); err != nil {
			return err
		}
		if action == "report" && valid {
			_, err := tx.ExecContext(ctx, "INSERT INTO social_reports(actor,target,reason) VALUES($1,$2,$3)", uid, target, value)
			return err
		}
		if action == "block" {
			_, err := tx.ExecContext(ctx, `WITH cut AS (DELETE FROM connections WHERE `+pairSQL+`),
   cleared AS (UPDATE messages SET seen=true WHERE `+pairSQL+` AND NOT seen)
   INSERT INTO blocks VALUES($1,$2) ON CONFLICT DO NOTHING`, uid, target)
			return err
		}
		if action == "unblock" && state == "blocked" {
			_, err := tx.ExecContext(ctx, "DELETE FROM blocks WHERE actor=$1 AND target=$2", uid, target)
			return err
		}
		if state == "hidden" {
			return errDenied
		}
	}
	var rows *sql.Rows
	var err error
	switch action {
	case "profile":
		var item socialItem
		item.State = state
		err = tx.QueryRowContext(ctx, `SELECT a.nick,a.avatar,CASE WHEN $2 THEN a.presence ELSE `+visibleStatus+` END,a.playing FROM accounts a WHERE id=$1`, target, state == "self").Scan(&item.Nick, &item.Avatar, &item.Status, &item.Game)
		if state != "friend" && state != "self" {
			item.Status = ""
		}
		if item.Status != "playing" {
			item.Game = ""
		}
		out.Items = []socialItem{item}
		return err
	case "request":
		if state != "none" {
			return errConflict
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO connections(sender,recipient) VALUES($1,$2)", uid, target)
		return err
	case "accept":
		if state != "incoming" {
			return errDenied
		}
		_, err = tx.ExecContext(ctx, "UPDATE connections SET accepted=true WHERE sender=$2 AND recipient=$1", uid, target)
		return err
	case "cancel", "reject", "remove":
		if state != map[string]string{"cancel": "outgoing", "reject": "incoming", "remove": "friend"}[action] {
			return errDenied
		}
		_, err = tx.ExecContext(ctx, `WITH cut AS (DELETE FROM connections WHERE `+pairSQL+`) UPDATE messages SET seen=true WHERE `+pairSQL+` AND NOT seen`, uid, target)
		return err
	case "contacts":
		if state != "self" && state != "friend" {
			return errDenied
		}
		rows, err = tx.QueryContext(ctx, `WITH peers AS (
    SELECT CASE WHEN sender=$2 THEN recipient ELSE sender END AS peer,
    CASE WHEN accepted THEN 'friend' WHEN sender=$2 THEN 'outgoing' ELSE 'incoming' END AS relation
    FROM connections WHERE (sender=$2 OR recipient=$2) AND ($1=$2 OR accepted)
    UNION ALL SELECT target,'blocked' FROM blocks WHERE actor=$2 AND $1=$2)
   SELECT a.id,a.nick,relation,CASE WHEN relation='friend' AND $1=$2 THEN `+visibleStatus+` ELSE '' END,
    (SELECT count(*) FROM messages WHERE recipient=$1 AND sender=a.id AND NOT seen)
   FROM peers JOIN accounts a ON a.id=peer WHERE a.id>$3 AND ($1=$2 OR NOT EXISTS
    (SELECT FROM blocks WHERE (actor=$1 AND target=a.id) OR (actor=a.id AND target=$1)))
   ORDER BY a.id LIMIT 5`, uid, target, in.Cursor)
	case "activity":
		if state != "friend" && state != "self" {
			return errDenied
		}
		rows, err = tx.QueryContext(ctx, `SELECT id,game,title,`+stamp+` FROM activity WHERE player=$1 AND ($2::bigint=0 OR id<$2) ORDER BY id DESC LIMIT 5`, target, in.Cursor)
	default:
		if state != "friend" {
			return errDenied
		}
		switch action {
		case "send", "invite":
			if !valid || (action == "invite" && !gameID.MatchString(value)) {
				return errDenied
			}
			game := ""
			if action == "invite" {
				game = value
				value = ""
				if in.verifiedInvite {
					value = in.Code
				} else if in.Code != "" {
					if err := tx.QueryRowContext(ctx, `SELECT l.code FROM lobbies l JOIN lobby_members m ON l.code=m.room
 WHERE m.player=$1 AND m.expires>now() AND l.code=$2 AND l.game=$3 AND l.started IS NULL`, uid, in.Code, game).Scan(&value); err != nil {
						return err
					}
				}
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO messages(sender,recipient,body,game) VALUES($1,$2,$3,$4)", uid, target, value, game)
			return err
		case "read":
			_, err = tx.ExecContext(ctx, "UPDATE messages SET seen=true WHERE sender=$2 AND recipient=$1 AND id<=$3 AND NOT seen", uid, target, in.Cursor)
			if err != nil {
				return err
			}
			return heartbeat(ctx, tx, uid, false, out)
		case "history":
			rows, err = tx.QueryContext(ctx, `SELECT m.id,a.nick,m.body,m.game,`+stamp+` FROM messages m JOIN accounts a ON a.id=m.sender WHERE `+pairSQL+`
    AND ($3::bigint=0 OR m.id<$3) ORDER BY m.id DESC LIMIT 5`, uid, target, in.Cursor)
		default:
			return errDenied
		}
	}
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if len(out.Items) == 4 {
			out.Next = out.Items[3].ID
			break
		}
		var i socialItem
		switch action {
		case "history":
			err = rows.Scan(&i.ID, &i.Nick, &i.Text, &i.Game, &i.At)
		case "contacts":
			err = rows.Scan(&i.ID, &i.Nick, &i.State, &i.Status, &i.Unread)
		case "activity":
			err = rows.Scan(&i.ID, &i.Game, &i.Title, &i.At)
		}
		if err != nil {
			return err
		}
		out.Items = append(out.Items, i)
	}
	return rows.Err()
}

func pairKey(a, b int64) string { return fmt.Sprintf("friends:%d:%d", min(a, b), max(a, b)) }
