package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
)

var cliCode = regexp.MustCompile(`^[a-f0-9]{8}$`)

func cliBrowser(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	switch in.Action {
	case "cliApprove":
		code := strings.ToLower(strings.TrimSpace(in.Code))
		if !cliCode.MatchString(code) {
			return errDenied
		}
		var id int64
		return tx.QueryRowContext(ctx, `UPDATE developer_cli_requests SET account_id=$2
		 WHERE code=$1 AND expires>now() AND account_id IS NULL RETURNING account_id`, digest(code), uid).Scan(&id)
	case "cliTokens":
		return tx.QueryRowContext(ctx, `SELECT coalesce(json_agg(t ORDER BY t.id DESC),'[]') FROM
		 (SELECT id,created_at,expires FROM developer_cli_tokens WHERE account_id=$1 AND expires>now()) t`, uid).Scan(&out.Developer)
	case "cliRevoke":
		_, err := tx.ExecContext(ctx, `DELETE FROM developer_cli_tokens WHERE id=$1 AND account_id=$2`, in.Job, uid)
		return err
	}
	return errDenied
}

func cliBearer(r *http.Request) string {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if ok && keyRE.MatchString(token) {
		return token
	}
	return ""
}

func developerCLI(db *sql.DB) http.Handler {
	var starts, polls limiter
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		ctx := r.Context()
		var err error
		switch r.PathValue("action") {
		case "start":
			if !starts.allow("start", 600) {
				http.Error(w, "too many requests", http.StatusTooManyRequests)
				return
			}
			ticket, code := secret(32), secret(4)
			if _, err = db.ExecContext(ctx, `DELETE FROM developer_cli_requests WHERE expires<=now()`); err == nil {
				_, err = db.ExecContext(ctx, `DELETE FROM developer_cli_tokens WHERE expires<=now()`)
			}
			if err == nil {
				_, err = db.ExecContext(ctx, `INSERT INTO developer_cli_requests(ticket,code) VALUES($1,$2)`, digest(ticket), digest(code))
			}
			if err == nil {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]any{"ticket": ticket, "code": code, "expires_in": 300, "interval": 5})
				return
			}
		case "poll":
			var input struct{ Ticket string }
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256))
			if dec.Decode(&input) != nil || dec.Decode(&struct{}{}) != io.EOF || !keyRE.MatchString(input.Ticket) {
				http.Error(w, "invalid ticket", http.StatusBadRequest)
				return
			}
			if !polls.allow(input.Ticket, 120) {
				http.Error(w, "too many requests", http.StatusTooManyRequests)
				return
			}
			var nick string
			nick, err = claimDeveloperCLI(ctx, db, digest(input.Ticket))
			if errors.Is(err, sql.ErrNoRows) {
				http.Error(w, "expired or revoked", http.StatusGone)
				return
			}
			if err == nil {
				if nick == "" {
					w.WriteHeader(http.StatusAccepted)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]string{"nick": nick})
				return
			}
		case "revoke":
			token := cliBearer(r)
			if token == "" {
				http.Error(w, "invalid token", http.StatusUnauthorized)
				return
			}
			_, err = db.ExecContext(ctx, `DELETE FROM developer_cli_tokens WHERE digest=$1`, digest(token))
			if err == nil {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		default:
			http.NotFound(w, r)
			return
		}
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	})
}

func claimDeveloperCLI(ctx context.Context, db *sql.DB, ticket []byte) (string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var uid sql.NullInt64
	var issued bool
	if err := tx.QueryRowContext(ctx, `SELECT account_id,issued FROM developer_cli_requests
	 WHERE ticket=$1 AND expires>now() FOR UPDATE`, ticket).Scan(&uid, &issued); err != nil || !uid.Valid {
		return "", err
	}
	if !issued {
		if _, err := tx.ExecContext(ctx, `INSERT INTO developer_cli_tokens(digest,account_id) VALUES($1,$2)`, ticket, uid.Int64); err != nil {
			return "", err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE developer_cli_requests SET issued=true WHERE ticket=$1`, ticket); err != nil {
			return "", err
		}
	}
	var nick string
	if err := tx.QueryRowContext(ctx, `SELECT a.nick FROM developer_cli_tokens t JOIN accounts a ON a.id=t.account_id
	 WHERE t.digest=$1 AND t.expires>now()`, ticket).Scan(&nick); err != nil {
		return "", err
	}
	return nick, tx.Commit()
}
