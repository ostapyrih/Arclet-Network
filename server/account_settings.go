package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type privateAccountSettings struct {
	Nick        string `json:"nick"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
}

func normalizeAccountName(raw string) (string, bool) {
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			return "", false
		}
	}
	name := strings.TrimSpace(raw)
	return name, utf8.ValidString(name) && len(name) <= 256 && utf8.RuneCountInString(name) <= 64
}

func normalizeAccountEmail(raw string) (string, bool) {
	email := strings.TrimSpace(raw)
	if email == "" {
		return "", true
	}
	if len(email) > 254 {
		return "", false
	}
	addr, err := mail.ParseAddress(email)
	return email, err == nil && addr.Address == email
}

func sameOriginAccountJSON(r *http.Request) bool {
	if r.Header.Get("Content-Type") != "application/json" {
		return false
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "cross-site":
		return false
	case "same-site":
		return website.trusted(r)
	}
	if website.trusted(r) {
		return true
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host != r.Host || u.User != nil || u.Path != "" || u.RawQuery != "" ||
			u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
			return false
		}
	}
	return true
}

func accountRequestJSON(w http.ResponseWriter, r *http.Request, dest any) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	if err != nil || !utf8.Valid(raw) {
		return false
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(dest) == nil && d.Decode(&struct{}{}) == io.EOF
}

var errCurrentAccountPassword = errors.New("incorrect account password")

func accountSettingsHTTP(db *sql.DB, budget *limiter, workers chan struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		reply := func(status int, v any) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(v)
		}
		fail := func(status int, code string) { reply(status, map[string]string{"error": code}) }
		if !sameOriginAccountJSON(r) {
			fail(http.StatusForbidden, "forbidden")
			return
		}
		c, err := r.Cookie(cookieName)
		if err != nil || !keyRE.MatchString(c.Value) {
			fail(http.StatusUnauthorized, "denied")
			return
		}

		op := r.PathValue("op")
		var name, email, current, next string
		switch op {
		case "account-settings":
			if !accountRequestJSON(w, r, &struct{}{}) {
				fail(http.StatusBadRequest, "invalid")
				return
			}
		case "account-profile":
			var in struct {
				DisplayName *string `json:"display_name"`
				Email       *string `json:"email"`
			}
			if !accountRequestJSON(w, r, &in) || in.DisplayName == nil || in.Email == nil {
				fail(http.StatusBadRequest, "invalid")
				return
			}
			var valid bool
			if name, valid = normalizeAccountName(*in.DisplayName); !valid {
				fail(http.StatusBadRequest, "invalid_name")
				return
			}
			if email, valid = normalizeAccountEmail(*in.Email); !valid {
				fail(http.StatusBadRequest, "invalid_email")
				return
			}
		case "account-password":
			var in struct {
				CurrentPassword *string `json:"current_password"`
				NewPassword     *string `json:"new_password"`
			}
			if !accountRequestJSON(w, r, &in) || in.CurrentPassword == nil || in.NewPassword == nil {
				fail(http.StatusBadRequest, "invalid")
				return
			}
			current, next = *in.CurrentPassword, *in.NewPassword
			if len(next) < 10 || len(next) > 63 {
				fail(http.StatusBadRequest, "invalid_password_length")
				return
			}
		}

		if op != "account-settings" && !budget.allow("session:"+c.Value, 120) {
			fail(http.StatusTooManyRequests, "busy")
			return
		}
		if op == "account-password" {
			select {
			case workers <- struct{}{}:
				defer func() { <-workers }()
			default:
				fail(http.StatusTooManyRequests, "busy")
				return
			}
		}

		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		token := digest(c.Value)
		var out privateAccountSettings
		var newToken string
		if op == "account-settings" {
			err = db.QueryRowContext(ctx, `SELECT a.nick,coalesce(a.display_name,''),coalesce(a.email,'')
			 FROM sessions s JOIN accounts a ON a.id=s.account_id
			 WHERE s.digest=$1 AND s.device IS NULL AND s.expires>now()`, token).Scan(&out.Nick, &out.DisplayName, &out.Email)
		} else {
			out, newToken, err = updateAccountSettings(ctx, db, token, op, name, email, current, next)
		}
		switch {
		case errors.Is(err, sql.ErrNoRows):
			fail(http.StatusUnauthorized, "denied")
		case errors.Is(err, errCurrentAccountPassword):
			fail(http.StatusForbidden, "incorrect_password")
		case err != nil:
			log.Print("account settings transaction failed")
			fail(http.StatusServiceUnavailable, "unavailable")
		case newToken != "":
			writeWebSessionCookie(w, newToken, 30*86400)
			reply(http.StatusOK, struct{}{})
		default:
			reply(http.StatusOK, out)
		}
	}
}

func updateAccountSettings(ctx context.Context, db *sql.DB, token []byte, op, name, email, current, next string) (out privateAccountSettings, newToken string, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return out, "", err
	}
	defer tx.Rollback()

	// Lock the account (not the session) first, as in login and recovery.
	// Recheck the cookie under that lock: another password change or recovery
	// can revoke the session while this request waits for the account.
	var uid int64
	if err := tx.QueryRowContext(ctx, `SELECT a.id FROM accounts a
	 WHERE a.id=(SELECT account_id FROM sessions WHERE digest=$1 AND device IS NULL AND expires>clock_timestamp())
	 FOR UPDATE`, token).Scan(&uid); err != nil {
		return out, "", err
	}
	var valid bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions
	 WHERE digest=$1 AND account_id=$2 AND device IS NULL AND expires>clock_timestamp())`, token, uid).Scan(&valid); err != nil {
		return out, "", err
	}
	if !valid {
		return out, "", sql.ErrNoRows
	}

	if op == "account-profile" {
		err = tx.QueryRowContext(ctx, `UPDATE accounts SET display_name=nullif($2,''),email=nullif($3,'')
		 WHERE id=$1 RETURNING nick,coalesce(display_name,''),coalesce(email,'')`, uid, name, email).Scan(&out.Nick, &out.DisplayName, &out.Email)
	} else {
		var salt, hash []byte
		if err := tx.QueryRowContext(ctx, "SELECT salt,password_hash FROM accounts WHERE id=$1", uid).Scan(&salt, &hash); err != nil {
			return out, "", err
		}
		if len(current) < 10 || len(current) > 128 || !equal(hash, derive(current, salt)) {
			return out, "", errCurrentAccountPassword
		}
		salt = []byte(secret(16))
		if _, err := tx.ExecContext(ctx, "UPDATE accounts SET salt=$2,password_hash=$3 WHERE id=$1", uid, salt, derive(next, salt)); err != nil {
			return out, "", err
		}
		// Browser sessions end, including this old cookie. Device sessions,
		// CLI grants and the recovery code deliberately keep working.
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE account_id=$1 AND device IS NULL", uid); err != nil {
			return out, "", err
		}
		var session result
		if err := issue(ctx, tx, request{}, uid, &session); err != nil {
			return out, "", err
		}
		newToken = session.Token
	}
	if err != nil {
		return out, "", err
	}
	return out, newToken, tx.Commit()
}
