package main

import (
	"bytes"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Called by the disposable local PostgreSQL integration test. Runs the public
// HTTP entry point and real loopback UDP with synthetic test players only.
func verifySessionOnlyMatchmaking(t *testing.T, db *sql.DB) {
	t.Helper()
	t.Setenv("ARCLET_ENV", "production")
	if _, err := db.Exec("INSERT INTO session_policy VALUES('garden',256,2,true,true,false,false),('garden',257,2,false,true,false,false)"); err != nil {
		t.Fatal(err)
	}
	h, err := beginHub(db, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer h.shutdown()
	auth := identity(db, h)
	actor := func(uid int64) request {
		d := secret(32)
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		var out result
		if err = issue(t.Context(), tx, request{Device: d}, uid, &out); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
		v := 256
		return request{Device: d, Token: out.Token, Game: "garden", Version: &v}
	}
	a, b := actor(1), actor(2)
	call := func(who request, action string, expected int) result {
		t.Helper()
		who.Action = action
		wire, err := json.Marshal(who)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/id/lobby", bytes.NewReader(wire))
		req.SetPathValue("op", "lobby")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		auth.ServeHTTP(w, req)
		if w.Code != expected {
			t.Fatalf("%s status %d want %d: %s", action, w.Code, expected, w.Body.String())
		}
		if expected == http.StatusGone {
			reason := "Legacy lobbies retired"
			switch {
			case retiredWorldAction(action):
				reason = "Arclet Worlds retired"
			}
			if !strings.Contains(w.Body.String(), reason) {
				t.Fatal(w.Body.String())
			}
			return result{}
		}
		var out result
		if err = json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, old := range []string{"create", "quick", "join", "current", "leave", "ready", "unready", "start", "ticket", "worldCreate", "worldList", "worldJoin"} {
		call(a, old, http.StatusGone)
	}
	a.Limit, a.Public, a.Operation, a.Text = 2, true, "relay", "arena"
	created := call(a, "sessionCreate", 200)
	if created.Lobby == nil || !created.Lobby.Host || created.Capacity != 2 {
		t.Fatal(created)
	}
	// The same signed version supports bigger rooms without relaxing the
	// platform maximum, mode restrictions, owner restrictions or saving rules.
	wide := a
	wide.Limit, wide.Public = 8, false
	if room := call(wide, "sessionCreate", 200); room.Lobby == nil || room.Capacity != 8 {
		t.Fatal(room)
	}
	for _, size := range []int{1, 32} {
		wide.Limit = size
		if room := call(wide, "sessionCreate", 200); room.Lobby == nil || room.Capacity != size {
			t.Fatal(room)
		}
	}
	wide.Limit = 33
	call(wide, "sessionCreate", 409)
	wide.Limit = 0
	call(wide, "sessionCreate", 409)
	wide.Limit, wide.Operation = 8, "wasm"
	call(wide, "sessionCreate", 409)
	wide.Operation, wide.Detail = "relay", "saved"
	call(wide, "sessionCreate", http.StatusConflict)
	ownerOnly := b
	ownerVersion := 257
	ownerOnly.Version, ownerOnly.Limit, ownerOnly.Operation = &ownerVersion, 8, "relay"
	call(ownerOnly, "sessionCreate", 409)

	find := b
	find.Text, find.Operation = "arena", "relay"
	listing := call(find, "sessionFind", 200)
	if len(listing.Items) != 1 || listing.Items[0].Text != created.Lobby.Code {
		t.Fatal(listing.Items)
	}
	b.Code, a.Code = created.Lobby.Code, created.Lobby.Code
	joined := call(b, "sessionJoin", 200)
	if joined.Lobby == nil || joined.Lobby.Host || joined.Lobby.Code != a.Code {
		t.Fatal(joined)
	}
	call(a, "sessionStart", 200)
	// Check that an ordinary, authenticated client ping reaches the modern hub.
	ping := func(ticket string) {
		key, err := hex.DecodeString(ticket)
		if err != nil || len(key) != 32 {
			t.Fatal("invalid ticket", err)
		}
		dst := h.local.socket.LocalAddr().(*net.UDPAddr)
		conn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: dst.Port})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if err = conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		var packet [31]byte
		id := sha512.Sum512(key)
		copy(packet[:8], id[:8])
		le.PutUint32(packet[8:], 1)
		packet[12] = 1
		copy(packet[15:], tag(key, packet[:15]))
		if _, err = conn.Write(packet[:]); err != nil {
			t.Fatal(err)
		}
		var response [128]byte
		n, err := conn.Read(response[:])
		if err != nil || n != 36 || response[12] != 129 || response[19] != 1 {
			t.Fatalf("invalid Sessions ping reply: %d / %v", n, err)
		}
	}
	ping(created.Ticket)
	ping(joined.Ticket)
	resumed := call(b, "sessionResume", 200)
	if resumed.Ticket == joined.Ticket || resumed.Lobby == nil || !resumed.Lobby.Started {
		t.Fatal("resume did not issue a fresh ticket")
	}
	ping(resumed.Ticket)
	var old int
	if err = db.QueryRow("SELECT count(*) FROM lobbies").Scan(&old); err != nil || old != 0 {
		t.Fatal("legacy lobby path wrote a row", old, err)
	}

}
