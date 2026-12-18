package main

import (
	"bytes"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// With a disposable database, use authenticated HTTPS-handler requests and
// real UDP datagrams for two independent game clients.
func verifyAutoMatchmaking(t *testing.T, db *sql.DB, transport string) {
	t.Helper()
	t.Setenv("ARCLET_ENV", "production")
	exec := func(q string, args ...any) {
		t.Helper()
		if _, e := db.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec(`INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES ('GardenThird','a','b','c');
 INSERT INTO session_policy VALUES('garden',256,4,false,true,false,false),('garden',257,4,false,true,false,false)`)
	if transport == "wasm" {
		exec("UPDATE session_policy SET wasm=true WHERE game='garden' AND version=256")
		exec("INSERT INTO match_modules(game,version,wasm,rpc) VALUES('garden',256,$1,false)", serviceWASMFixture(false, false))
	}

	h, e := beginHub(db, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer h.shutdown()
	auth := identity(db, h)
	actor := func(uid int64) request {
		d := secret(32)
		tx, e := db.Begin()
		if e != nil {
			t.Fatal(e)
		}
		defer tx.Rollback()
		var out result
		if e = issue(t.Context(), tx, request{Device: d}, uid, &out); e != nil {
			t.Fatal(e)
		}
		if e = tx.Commit(); e != nil {
			t.Fatal(e)
		}
		v := 256
		return request{Device: d, Token: out.Token, Game: "garden", Version: &v}
	}
	a, b, c := actor(1), actor(2), actor(3)
	call := func(who request, action string, want int) result {
		t.Helper()
		who.Action = action
		wire, _ := json.Marshal(who)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/id/lobby", bytes.NewReader(wire))
		req.SetPathValue("op", "lobby")
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		auth.ServeHTTP(rr, req)
		if rr.Code != want {
			t.Errorf("%s: got %d want %d: %s", action, rr.Code, want, rr.Body.String())
			return result{}
		}
		var out result
		if json.Unmarshal(rr.Body.Bytes(), &out) != nil {
			t.Errorf("invalid reply for %s", action)
		}
		return out
	}
	require := func(r result, want string) result {
		t.Helper()
		if r.Queue == nil || r.Queue.State != want {
			t.Fatalf("expected queue %s, got %+v", want, r.Queue)
		}
		return r
	}
	call(a, "queueJoin", 409)
	ownerToken := secret(32)
	exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,1,now()+interval '1 hour')", digest(ownerToken))
	configure := func(seats int, enabled bool, want int) {
		t.Helper()
		wire, err := json.Marshal(map[string]any{"version": 256, "transport": transport, "seats": seats, "enabled": enabled})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "/api/v1/developer/matchmaking/garden", bytes.NewReader(wire))
		r.SetPathValue("game", "garden")
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: cookieName, Value: ownerToken})
		w := httptest.NewRecorder()
		queueSettings(db).ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("enable queue: got %d want %d: %s", w.Code, want, w.Body.String())
		}
	}
	configure(5, true, 409) // Signed capacity is four.
	configure(2, true, 204) // Insert.
	configure(2, true, 204) // Upsert stays idempotent.
	first := require(call(a, "queueJoin", 200), "waiting")
	if first.Ticket != "" {
		t.Fatal("waiting gave UDP ticket")
	}
	a.Code = first.Queue.Ticket
	b.Code = a.Code
	require(call(b, "queuePoll", 200), "expired")
	require(call(a, "queueCancel", 200), "cancelled")
	require(call(a, "queuePoll", 200), "expired")
	a.Code = require(call(a, "queueJoin", 200), "waiting").Queue.Ticket
	b.Code = ""
	v := 257
	different := b
	different.Version = &v
	call(different, "queueJoin", 409)
	// A full hub reclaims nothing and does not issue a ticket from a failed allocation.
	h.mu.Lock()
	for i := range maxRooms {
		h.rooms[fmt.Sprint(i)] = &match{}
	}
	h.mu.Unlock()
	b.Code = require(call(b, "queueJoin", 200), "waiting").Queue.Ticket
	h.mu.Lock()
	for i := range maxRooms {
		delete(h.rooms, fmt.Sprint(i))
	}
	h.mu.Unlock()
	// Requests from two devices can race: one roster, with one ticket per person.
	var out [2]result
	var wg sync.WaitGroup
	for i, who := range []request{a, b} {
		wg.Add(1)
		go func() { defer wg.Done(); out[i] = call(who, "queuePoll", 200) }()
	}
	wg.Wait()
	aa, bb := require(out[0], "assigned"), require(out[1], "assigned")
	if aa.Lobby == nil || bb.Lobby == nil || aa.Lobby.Code != bb.Lobby.Code || aa.Ticket == bb.Ticket || aa.Ticket == a.Code || aa.Lobby.Public {
		t.Fatal("wrong roster/admission tickets", aa, bb)
	}
	otherA := actor(1)
	call(otherA, "queueJoin", 409)
	polled := require(call(a, "queuePoll", 200), "assigned")
	if polled.Ticket != aa.Ticket {
		t.Fatal("duplicate poll replaced live admission")
	}
	var matched int
	if e = db.QueryRow("SELECT matched_count FROM matchmaking_queues WHERE game='garden'").Scan(&matched); e != nil || matched != 1 {
		t.Fatal(matched, e)
	}
	require(call(a, "queueCancel", 200), "assigned")
	c.Code = aa.Lobby.Code
	call(c, "sessionJoin", 409)
	a.Code = aa.Lobby.Code
	call(a, "sessionStart", 409)
	openUDP := func() *net.UDPConn {
		t.Helper()
		dst := h.socket.LocalAddr().(*net.UDPAddr)
		conn, e := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: dst.Port})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	udpA, udpB := openUDP(), openUDP()
	ping := func(conn *net.UDPConn, ticket string, seq uint32) bool {
		t.Helper()
		k, e := hex.DecodeString(ticket)
		if e != nil || len(k) != 32 {
			t.Fatal("bad admission", e)
		}
		var packet [31]byte
		id := sha512.Sum512(k)
		copy(packet[:8], id[:8])
		le.PutUint32(packet[8:], seq)
		packet[12] = 1
		copy(packet[15:], tag(k, packet[:15]))
		conn.SetDeadline(time.Now().Add(time.Second))
		if _, e = conn.Write(packet[:]); e != nil {
			t.Fatal(e)
		}
		var b [128]byte
		for {
			n, e := conn.Read(b[:])
			if e != nil {
				t.Fatalf("ping failed: %v", e)
			}
			if n == 36 && b[12] == 129 && bytes.Equal(b[:8], id[:8]) && bytes.Equal(b[n-16:n], tag(k, b[:n-16])) {
				return b[19] == 1
			}
		}
	}
	if ping(udpA, aa.Ticket, 1) {
		t.Fatal("room started before full roster")
	}
	ping(udpB, bb.Ticket, 1)
	started := false
	for seq := uint32(2); seq < 15; seq++ {
		if ping(udpA, aa.Ticket, seq) {
			started = true
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !started {
		t.Fatal("room did not start after both connected")
	}
	b.Code = aa.Lobby.Code
	resumed := call(b, "sessionResume", 200)
	if resumed.Ticket == "" || resumed.Ticket == bb.Ticket || resumed.Lobby == nil || !resumed.Lobby.Started {
		t.Fatal("resume failed")
	}
	if !ping(udpB, resumed.Ticket, 1) {
		t.Fatal("resume did not restore started room")
	}
}

func TestQueueDoesNotStallBehindBlockedAccounts(t *testing.T) {
	pool := []queuePlayer{{id: 1}, {id: 2}, {id: 3}}
	blocks := map[[2]int64]bool{{1, 2}: true, {2, 1}: true, {1, 3}: true, {3, 1}: true}
	matched := compatibleRoster(pool, blocks, 2)
	if len(matched) != 2 || matched[0].id != 2 || matched[1].id != 3 {
		t.Fatal(matched)
	}
}
