package main

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
	"unicode"
)

type award struct {
	Game     string `json:"game"`
	Code     string `json:"code"`
	Title    string `json:"title"`
	Goal     int32  `json:"goal"`
	Progress int32  `json:"progress"`
}

var awardGame = regexp.MustCompile("^[a-zA-Z0-9_-]{1,32}$")
var awardCode = regexp.MustCompile("^[a-z][a-z0-9_]{0,23}$")

// The account lock in action serializes revision allocation and commits.
func syncAwards(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if a := in.Award; a != nil {
		if !awardGame.MatchString(a.Game) || !awardCode.MatchString(a.Code) || len(a.Title) > 48 || strings.TrimSpace(a.Title) == "" || strings.IndexFunc(a.Title, unicode.IsControl) >= 0 || a.Goal < 1 || a.Progress < 0 || a.Progress > a.Goal {
			return errDenied
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO achievements(account_id,game,code,title,goal,progress) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(account_id,game,code) DO UPDATE SET progress=least(achievements.goal,excluded.progress),revision=excluded.revision
 WHERE achievements.progress<least(achievements.goal,excluded.progress)`, uid, a.Game, a.Code, a.Title, a.Goal, a.Progress)
		if err != nil {
			return err
		}
	}
	var a award
	err := tx.QueryRowContext(ctx, `SELECT game,code,title,goal,progress,revision FROM achievements WHERE account_id=$1 AND revision>$2 ORDER BY revision LIMIT 1`, uid, in.Cursor).Scan(&a.Game, &a.Code, &a.Title, &a.Goal, &a.Progress, &out.Next)
	if err == sql.ErrNoRows {
		return nil
	}
	if err == nil {
		out.Award = &a
	}
	return err
}

func listAwards(ctx context.Context, tx *sql.Tx, uid, cursor int64, profile bool, out *result) error {
	source := "achievements"
	if profile {
		source = "profile_presentable_awards"
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.revision,a.game,a.title||' · '||a.progress||'/'||a.goal FROM `+source+` a
	 WHERE a.account_id=$1 AND a.revision>$2 ORDER BY a.revision LIMIT 21`, uid, cursor)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if len(out.Items) == 20 {
			out.Next = out.Items[19].ID
			break
		}
		var item socialItem
		if err := rows.Scan(&item.ID, &item.Game, &item.Text); err != nil {
			return err
		}
		out.Items = append(out.Items, item)
	}
	return rows.Err()
}

func unlink(ctx context.Context, tx *sql.Tx, uid int64, device []byte, op string, in request, out *result) error {
	if device == nil {
		return errDenied
	}
	if err := tx.QueryRowContext(ctx, "SELECT owner_id=$2 FROM consoles WHERE device=$1 FOR UPDATE", device, uid).Scan(&out.Owner); err != nil {
		return err
	}
	var successor int64
	if out.Owner {
		rows, err := tx.QueryContext(ctx, `SELECT a.id,a.nick FROM profile_links p JOIN accounts a ON a.id=p.account_id WHERE p.device=$1 AND a.id<>$2 ORDER BY p.slot`, device, uid)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var nick string
			if err := rows.Scan(&id, &nick); err != nil {
				return err
			}
			if nick == in.Nick {
				successor = id
			}
			out.Items = append(out.Items, socialItem{Nick: nick})
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	if op == "links" {
		return nil
	}
	if len(out.Items) > 0 && successor == 0 || in.Nick != "" && successor == 0 {
		return errConflict
	}
	for _, stmt := range []string{"DELETE FROM sessions WHERE device=$1 AND slot=$2", "DELETE FROM pair_requests WHERE device=$1 AND slot=$2", "DELETE FROM profile_links WHERE device=$1 AND slot=$2"} {
		if _, err := tx.ExecContext(ctx, stmt, device, in.Slot); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM commands WHERE device=$1 AND (requester=$2 OR $3)", device, uid, out.Owner); err != nil {
		return err
	}
	if !out.Owner {
		return nil
	}
	if out.Owner {
		if _, err := tx.ExecContext(ctx, `DELETE FROM java_private_media WHERE device=$1`, device); err != nil {
			return err
		}
	}
	if successor != 0 {
		_, err := tx.ExecContext(ctx, "UPDATE consoles SET owner_id=$2,developer_mode=false,developer_allowed=true WHERE device=$1", device, successor)
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM consoles WHERE device=$1", device)
	return err
}
