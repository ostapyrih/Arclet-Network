package clouddata

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Two independent, disposable loopback deployments. The fixture emulates
// a verified authority, not a way to issue real launches.
func TestLocalAPI(t *testing.T) {
	dev, prod := disposable(t), disposable(t)
	files := map[string]*Blobs{}
	for _, env := range []string{"development", "production"} {
		var err error
		files[env], err = OpenBlobs(t.TempDir())
		must(t, err)
	}
	base := Launch{Scope: scope(), Channel: "test"}
	grants := map[string]Launch{"alice": base, "revoked": base, "changing": base, "tx-denied": base, "revoke-at-inspect": base}
	for token, edit := range map[string]func(*Launch){
		"bob":           func(l *Launch) { l.AccountID = 2 },
		"other":         func(l *Launch) { l.Game = "pond" },
		"no-files":      func(l *Launch) { l.CanFiles = false },
		"no-db":         func(l *Launch) { l.CanDatabase = false },
		"server":        func(l *Launch) { l.Server = true; l.Device = "" },
		"expired":       func(l *Launch) { l.Expires = time.Now().Add(-time.Hour) },
		"wrong-channel": func(l *Launch) { l.Channel = "store" },
		"unknown":       func(l *Launch) { l.Channel = "unknown" },
		"store":         func(l *Launch) { l.Environment = "production"; l.Channel = "store" },
		"unsigned":      func(l *Launch) { l.Environment = "production"; l.Channel = "store"; l.BuildSHA512 = "" },
		"test-in-prod":  func(l *Launch) { l.Environment = "production" },
	} {
		l := base
		edit(&l)
		grants[token] = l
	}
	server := func(db *sql.DB, env string) *httptest.Server {
		_, err := db.Exec("CREATE TABLE fixture_leases (token text PRIMARY KEY, active boolean NOT NULL)")
		must(t, err)
		for key := range grants {
			_, err = db.Exec("INSERT INTO fixture_leases VALUES ($1,$2)", key, key != "revoked")
			must(t, err)
		}
		verify := func(ctx context.Context, tx *sql.Tx, token string) (Launch, error) {
			const q = "SELECT active FROM fixture_leases WHERE token=$1"
			var active bool
			var err error
			if tx == nil {
				err = db.QueryRowContext(ctx, q, token).Scan(&active)
			} else {
				var mode string
				if err = tx.QueryRowContext(ctx, "SHOW transaction_read_only").Scan(&mode); err != nil {
					return Launch{}, err
				}
				query := q
				if mode == "off" {
					query += " FOR SHARE"
				}
				err = tx.QueryRowContext(ctx, query, token).Scan(&active)
			}
			if err != nil || !active {
				return Launch{}, errors.New("sensitive fixture diagnostic")
			}
			l := grants[token]
			if tx != nil {
				if token == "tx-denied" {
					return Launch{}, ErrDenied
				}
				if token == "changing" {
					l.AccountID++
				}
			}
			return l, nil
		}
		inspect := func(ctx context.Context, r io.Reader) error {
			p, e := io.ReadAll(r)
			if e != nil {
				return e
			}
			switch string(p) {
			case "reject":
				return errors.New("scanner detail")
			case "revoke":
				_, e = db.ExecContext(ctx, "UPDATE fixture_leases SET active=false WHERE token='revoke-at-inspect'")
			}
			return e
		}
		h, err := NewLocalAPI(db, env, verify, inspect, files[env])
		must(t, err)
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return srv
	}
	d, p := server(dev, "development"), server(prod, "production")
	const doc = "/database/inventory/sword"
	const file = "/files/images/logo"
	send := func(s *httptest.Server, token, method, path, revision, body string, status int, headers ...string) (http.Header, string) {
		t.Helper()
		r, e := http.NewRequestWithContext(t.Context(), method, s.URL+"/api/v1/cloud-data"+path, strings.NewReader(body))
		must(t, e)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if revision != "" {
			r.Header.Set("Arclet-Schema", "1")
			r.Header.Set("Arclet-Revision", revision)
		}
		if method == "PUT" {
			r.Header.Set("Content-Type", "application/json")
			if strings.HasPrefix(path, "/files/") {
				r.Header.Set("Content-Type", "application/octet-stream")
				r.Header.Set("Arclet-SHA256", fmt.Sprintf("%x", sha256.Sum256([]byte(body))))
			}
		}
		for i := 0; i < len(headers); i += 2 {
			if strings.HasPrefix(headers[i], "+") {
				r.Header.Add(headers[i][1:], headers[i+1])
			} else {
				r.Header.Set(headers[i], headers[i+1])
			}
		}
		res, e := s.Client().Do(r)
		must(t, e)
		defer res.Body.Close()
		b, e := io.ReadAll(res.Body)
		must(t, e)
		if res.StatusCode != status || res.Header.Get("Cache-Control") != "private, no-store" || res.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s %s %s: got %d, want %d: %.100q", token, method, path, res.StatusCode, status, b)
		}
		if status >= 400 && (!json.Valid(b) || bytes.Contains(b, []byte("diagnostic")) || bytes.Contains(b, []byte("scanner detail"))) {
			t.Fatal(string(b))
		}
		return res.Header, string(b)
	}
	send(d, "", "GET", doc, "", "", 401)
	for _, tok := range []string{"revoked", "unknown", "wrong-channel", "expired", "server", "store", "no-db", "changing", "tx-denied", "not-issued"} {
		send(d, tok, "GET", doc, "", "", 403)
	}
	for _, tok := range []string{"alice", "test-in-prod", "unsigned"} {
		send(p, tok, "GET", doc, "", "", 403)
	}
	send(d, "no-files", "GET", file, "", "", 403)
	send(d, "alice", "GET", doc, "", "", 401, "+Authorization", "Bearer bob")
	send(d, "alice", "GET", doc+"?env=production", "", "", 400)
	send(d, "alice", "GET", doc, "", "", 400, "Arclet-Owner", "2")
	send(d, "alice", "GET", "/database/inventory/%73word", "", "", 400)
	send(d, "alice", "GET", "/database/ledger/score", "", "", 403)
	send(d, "alice", "PUT", "/database/credits/score", "0", "{}", 403)
	send(d, "alice", "PUT", doc, "", "{}", 400)
	send(d, "alice", "PUT", doc, "00", "{}", 400)
	send(d, "alice", "PUT", doc, "0", "{}", 400, "+Arclet-Revision", "1")
	send(d, "alice", "PUT", doc, "0", "{}", 415, "Content-Type", "text/plain")
	send(d, "alice", "PUT", doc, "0", strings.Repeat("X", maxDocument+1), 413)
	send(d, "alice", "PUT", doc, "0", "[]", 400)
	send(d, "alice", "POST", doc, "", "", 405)
	for _, tok := range []string{"changing", "tx-denied"} {
		send(d, tok, "PUT", doc, "0", "{}", 403)
		send(d, "alice", "GET", doc, "", "", 404)
	}
	h, _ := send(d, "alice", "PUT", doc, "0", `{"qty":3}`, 204)
	rev := h.Get("Arclet-Revision")
	if rev == "" || h.Get("Arclet-Schema") != "1" {
		t.Fatal(h)
	}
	h, b := send(d, "alice", "GET", doc, "", "", 200)
	if h.Get("Arclet-Revision") != rev || b != `{"qty": 3}` {
		t.Fatal(h, b)
	}
	send(d, "bob", "GET", doc, "", "", 404)
	send(d, "other", "GET", doc, "", "", 404)
	send(p, "store", "GET", doc, "", "", 404)
	send(p, "store", "PUT", doc, "0", `{"qty":9}`, 204)
	send(d, "alice", "PUT", doc, "0", "{}", 409)
	send(d, "alice", "PUT", doc, rev, "{}", 409, "Arclet-Schema", "2")
	send(d, "tx-denied", "DELETE", doc, rev, "", 403)
	_, b = send(d, "alice", "GET", "/database/inventory", "", "", 200)
	if !strings.Contains(b, `"revision":"`+rev+`"`) || !strings.Contains(b, `"key":"sword"`) {
		t.Fatal(b)
	}
	_, b = send(d, "alice", "GET", "/database/inventory", "", "", 200, "Arclet-After", "sword")
	if strings.TrimSpace(b) != "[]" {
		t.Fatal(b)
	}
	h, _ = send(d, "alice", "PUT", doc, rev, "{}", 204)
	send(d, "alice", "DELETE", doc, rev, "", 409)
	send(d, "alice", "DELETE", doc, h.Get("Arclet-Revision"), "", 204)
	send(d, "alice", "GET", doc, "", "", 404)
	_, b = send(p, "store", "GET", doc, "", "", 200)
	if b != `{"qty": 9}` {
		t.Fatal(b)
	}
	send(d, "alice", "PUT", file, "0", "ok", 400, "Arclet-SHA256", "invalid")
	send(d, "alice", "PUT", file, "0", "ok", 422, "Arclet-SHA256", strings.Repeat("0", 64))
	send(d, "alice", "PUT", file, "0", "reject", 422)
	send(d, "revoke-at-inspect", "PUT", file, "0", "revoke", 403)
	send(d, "tx-denied", "PUT", file, "0", "ok", 403)
	send(d, "alice", "GET", file, "", "", 404)
	payload := strings.Repeat("\x00\x82Z", blockSize)
	h, _ = send(d, "alice", "PUT", file, "0", payload, 204)
	rev = h.Get("Arclet-Revision")
	send(d, "alice", "PUT", file, rev, "reject", 422)
	h, b = send(d, "alice", "GET", file, "", "", 200)
	if b != payload || h.Get("Arclet-Revision") != rev || h.Get("Arclet-SHA256") != fmt.Sprintf("%x", sha256.Sum256([]byte(payload))) || h.Get("Content-Disposition") != "attachment" {
		t.Fatal(h)
	}
	send(d, "bob", "GET", file, "", "", 404)
	send(p, "store", "GET", file, "", "", 404)
	_, b = send(d, "alice", "GET", "/files/images", "", "", 200)
	if !strings.Contains(b, h.Get("Arclet-SHA256")) {
		t.Fatal(b)
	}
	// A damaged file must not emit any payload or success headers.
	n, e := strconv.ParseInt(rev, 10, 64)
	must(t, e)
	must(t, os.Truncate(files["development"].path(n), blockSize))
	h, _ = send(d, "alice", "GET", file, "", "", 422)
	if h.Get("Arclet-Revision") != "" {
		t.Fatal(h)
	}
	send(d, "alice", "DELETE", file, rev, "", 204)
	send(d, "alice", "GET", file, "", "", 404)
}
