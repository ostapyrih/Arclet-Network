package main

import (
	"context"
	"database/sql"
	"strings"
)

type lobbyView struct {
	Code    string `json:"code"`
	Game    string `json:"game"`
	Version int    `json:"version"`
	Host    bool   `json:"host"`
	Public  bool   `json:"public"`
	Started bool   `json:"started"`
}

// One membership per account. Serialize seat allocation and simultaneous quick
// searches, including when there is no matching room to lock yet.
func lobby(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	exec := func(query string, args ...any) error { _, err := tx.ExecContext(ctx, query, args...); return err }
	// Profiles without a room are the common web poll. Avoid serializing these.
	if in.Action == "current" {
		var active bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM lobby_members WHERE player=$1)", uid).Scan(&active); err != nil || !active {
			return err
		}
	}
	if err := exec("SELECT pg_advisory_xact_lock(830001)"); err != nil {
		return err
	}
	if err := exec("DELETE FROM lobby_members WHERE expires<=now()"); err != nil {
		return err
	}
	if err := exec(`DELETE FROM lobbies l WHERE NOT EXISTS (SELECT FROM lobby_members WHERE player=l.host AND room=l.code)
 OR (started IS NOT NULL AND (started<now()-CASE WHEN match_mode IS NULL THEN interval '5 minutes' ELSE interval '30 minutes' END
 OR (SELECT count(*) FROM lobby_members WHERE room=l.code)<2))`); err != nil {
		return err
	}

	var code string
	err := tx.QueryRowContext(ctx, "SELECT room FROM lobby_members WHERE player=$1", uid).Scan(&code)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	in.Code = strings.ToLower(strings.TrimSpace(in.Code))
	if in.Action == "current" && code == "" {
		return nil
	}
	if in.Action == "leave" && code == "" {
		return nil
	}
	if in.Action == "create" || in.Action == "quick" || in.Action == "join" {
		if code != "" || !gameID.MatchString(in.Game) || in.Version == nil || *in.Version < 0 || *in.Version > 16777215 {
			return errConflict
		}
		var managed bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM session_policy WHERE game=$1 AND version=$2)", in.Game, *in.Version).Scan(&managed); err != nil {
			return err
		}
		if managed {
			return errConflict
		}
		if in.Device == "" {
			var installed bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM consoles c JOIN profile_links p USING(device)
 WHERE p.account_id=$1 AND c.games->>($2::text)=$3::int::text)`, uid, in.Game, *in.Version).Scan(&installed); err != nil {
				return err
			}
			if !installed {
				return errConflict
			}
		}
		if in.Action != "create" {
			if in.Action == "join" && len(in.Code) != 8 {
				return errConflict
			}
			if in.Action == "quick" {
				in.Code = ""
			}
			err = tx.QueryRowContext(ctx, `SELECT l.code FROM lobbies l
 WHERE l.game=$1 AND l.version=$2 AND l.started IS NULL
 AND (CASE WHEN $3='' THEN l.public_room ELSE l.code=$3 END)
 AND (SELECT count(*) FROM lobby_members WHERE room=l.code)<4
 AND NOT EXISTS(SELECT FROM lobby_members m JOIN blocks b ON
 (b.actor=$4 AND b.target=m.player) OR (b.target=$4 AND b.actor=m.player) WHERE m.room=l.code)
 ORDER BY l.created LIMIT 1`, in.Game, *in.Version, in.Code, uid).Scan(&code)
			if err != nil && err != sql.ErrNoRows {
				return err
			}
			if code == "" && in.Action == "join" {
				return errConflict
			}
		}
		if code == "" {
			code = secret(4)
			if err := exec("INSERT INTO lobbies(code,host,game,version,public_room) VALUES($1,$2,$3,$4,$5)", code, uid, in.Game, *in.Version, in.Action == "quick"); err != nil {
				return err
			}
		}
		if err := exec(`INSERT INTO lobby_members(room,player,seat)
 SELECT $1,$2,s FROM generate_series(0,3) s WHERE NOT EXISTS(SELECT FROM lobby_members WHERE room=$1 AND seat=s) ORDER BY s LIMIT 1`, code, uid); err != nil {
			return err
		}
	} else if code == "" || (in.Action != "current" && code != in.Code) {
		return errConflict
	}

	var room lobbyView
	if err := tx.QueryRowContext(ctx, `SELECT code,game,version,host=$2,public_room,started IS NOT NULL FROM lobbies WHERE code=$1`, code, uid).Scan(&room.Code, &room.Game, &room.Version, &room.Host, &room.Public, &room.Started); err != nil {
		return err
	}
	switch in.Action {
	case "leave":
		if room.Host || room.Started {
			return exec("DELETE FROM lobbies WHERE code=$1", code)
		}
		return exec("DELETE FROM lobby_members WHERE player=$1", uid)
	case "ready", "unready", "ticket":
		if in.Game != room.Game || in.Version == nil || *in.Version != room.Version {
			return errConflict
		}
		if in.Action == "ticket" {
			if !room.Started || in.Device == "" {
				return errConflict
			}
			if in.Operation != "" {
				if in.Operation != "relay" && in.Operation != "wasm" {
					return errConflict
				}
				var ok bool
				if err := tx.QueryRowContext(ctx, `UPDATE lobbies SET match_mode=$2 WHERE code=$1
 AND (match_mode IS NULL OR match_mode=$2)
 AND NOT EXISTS(SELECT FROM match_modules m WHERE m.game=lobbies.game AND m.version=lobbies.version AND capacity>0)
 AND (($2='wasm')=EXISTS(SELECT FROM match_modules m WHERE m.game=lobbies.game AND m.version=lobbies.version))
 RETURNING true`, code, in.Operation).Scan(&ok); err != nil {
					return errConflict
				}
			}
			out.Ticket = secret(32)
			if err := exec(`UPDATE lobby_members SET ticket_digest=$2,ticket_until=now()+interval '30 seconds',session_digest=$3 WHERE player=$1`, uid, digest(out.Ticket), digest(in.Token)); err != nil {
				return err
			}
		} else {
			if room.Started {
				return errConflict
			}
			if err := exec("UPDATE lobby_members SET ready=$2 WHERE player=$1", uid, in.Action == "ready"); err != nil {
				return err
			}
		}
	case "start":
		if !room.Host || room.Started {
			return errConflict
		}
		var ok bool
		if err := tx.QueryRowContext(ctx, "SELECT count(*)>=2 AND bool_and(ready) FROM lobby_members WHERE room=$1", code).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return errConflict
		}
		if err := exec("UPDATE lobbies SET started=now() WHERE code=$1", code); err != nil {
			return err
		}
		room.Started = true
	case "current", "create", "quick", "join":
	default:
		return errConflict
	}
	if err := exec("UPDATE lobby_members SET expires=now()+interval '90 seconds' WHERE player=$1", uid); err != nil {
		return err
	}
	out.Lobby = &room
	rows, err := tx.QueryContext(ctx, `SELECT m.seat+1,a.nick,CASE WHEN m.ready THEN 'ready' ELSE 'waiting' END FROM lobby_members m JOIN accounts a ON a.id=m.player WHERE room=$1 ORDER BY seat`, code)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item socialItem
		if err := rows.Scan(&item.ID, &item.Nick, &item.State); err != nil {
			return err
		}
		out.Items = append(out.Items, item)
	}
	return rows.Err()
}
