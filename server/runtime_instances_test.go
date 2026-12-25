package main

import (
	"bytes"
	"context"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"
)

// A small authority with arc_transfer(i64,i32)->i32 that approves only
// account 2. Existing session exports and ABI are unchanged.
func instanceWASM() []byte {
	b := []byte{0, 'a', 's', 'm', 1, 0, 0, 0}
	section := func(id byte, s []byte) { b = append(b, id, byte(len(s))); b = append(b, s...) }
	section(1, []byte{3, 0x60, 0, 1, 0x7f, 0x60, 3, 0x7f, 0x7f, 0x7f, 1, 0x7f, 0x60, 2, 0x7e, 0x7f, 1, 0x7f})
	section(3, []byte{3, 0, 1, 2})
	section(5, []byte{1, 0, 1})
	exports := []byte{4}
	for i, s := range []string{"memory", "arc_buffer", "arc_event", "arc_transfer"} {
		exports = append(exports, byte(len(s)))
		exports = append(exports, []byte(s)...)
		if i == 0 {
			exports = append(exports, 2, 0)
		} else {
			exports = append(exports, 0, byte(i-1))
		}
	}
	section(7, exports)
	section(10, []byte{3, 4, 0, 0x41, 0, 0x0b, 4, 0, 0x41, 0, 0x0b, 7, 0, 0x20, 0, 0x42, 2, 0x51, 0x0b})
	return b
}

func verifyRuntimeInstances(t *testing.T, db *sql.DB) {
	t.Helper()
	t.Setenv("ARCLET_ENV", "production")
	exec := func(q string, args ...any) {
		t.Helper()
		if _, e := db.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec(`INSERT INTO session_policy VALUES('garden',256,4,true,true,true,false),('garden',257,2,true,true,true,false);
 INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES('RuntimeThird','a','b','c')`)
	exec(`INSERT INTO match_modules(game,version,wasm,rpc) VALUES('garden',256,$1,false),('garden',257,$1,false)`, instanceWASM())
	adminToken, foreignToken := secret(32), secret(32)
	exec(`INSERT INTO developer_cli_tokens(digest,account_id) VALUES($1,1),($2,3)`, digest(adminToken), digest(foreignToken))
	port := 0
	if os.Getenv("ARCLET_INSTANCE_STUDIO_PILOT") != "" {
		port = 8788
	}
	h, e := beginHub(db, port)
	if e != nil {
		t.Fatal(e)
	}
	started := true
	defer func() {
		if started {
			h.shutdown()
		}
	}()
	if !h.startRuntimeManager(t.Context()) {
		t.Fatal("worker lock")
	}
	second, e := beginHub(db, 0)
	if e != nil {
		t.Fatal(e)
	}
	if second.startRuntimeManager(t.Context()) {
		second.shutdown()
		t.Fatal("two owners with one database")
	}
	second.shutdown()
	// Build the same public routes as main, with disposable synthetic sessions.
	router := func(h *hub) *http.ServeMux {
		mux := http.NewServeMux()
		mux.Handle("POST /api/v1/id/{op}", identity(db, h))
		mux.HandleFunc("POST /api/v1/developer/runtime/{game}", h.runtimeAdmin)
		return mux
	}
	routes := router(h)
	send := func(path, token string, in any, expected int) *httptest.ResponseRecorder {
		data, _ := json.Marshal(in)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rr := httptest.NewRecorder()
		routes.ServeHTTP(rr, req)
		if rr.Code != expected {
			t.Errorf("%s want %d got %d: %s", path, expected, rr.Code, rr.Body.String())
		}
		return rr
	}
	route := "/api/v1/developer/runtime/garden"
	act := func(in instanceAdminInput, want int) *httptest.ResponseRecorder {
		return send(route, adminToken, in, want)
	}
	act(instanceAdminInput{Action: "list"}, 200)
	send(route, foreignToken, instanceAdminInput{Action: "list"}, 404)
	version := 256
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
		return request{Device: d, Token: out.Token, Game: "garden", Version: &version}
	}
	owner, p, q := actor(1), actor(2), actor(3)
	client := func(in request, action, template, key string, code string, want int) result {
		in.Action, in.Text, in.Detail, in.Code = action, template, key, code
		rr := send("/api/v1/id/lobby", "", in, want)
		var out result
		if e := json.Unmarshal(rr.Body.Bytes(), &out); e != nil {
			t.Errorf("decode: %v", e)
		}
		return out
	}
	deny := instanceSpec{Template: "staff", Version: 256, Seats: 2, Limit: 1, AlwaysOn: true, IdleSeconds: 120}
	allow := instanceSpec{Template: "sector", Version: 256, Seats: 2, Limit: 2, AllowPlayers: true, Autostart: true, IdleSeconds: 120}
	act(instanceAdminInput{Action: "configure", Spec: &deny}, 200)
	act(instanceAdminInput{Action: "configure", Spec: &allow}, 200)
	client(p, "instanceJoin", "staff", "admin only", "", 403)
	client(p, "instanceJoin", "sector", "line\nbreak", "", 409)
	client(p, "instanceTransfer", "sector", "β/zone", "abc123abc123", 403)
	act(instanceAdminInput{Action: "start", Template: "staff", Key: "Control room"}, 200)
	ownerJoin := client(owner, "instanceJoin", "staff", "Control room", "", 200)
	if ownerJoin.Ticket == "" {
		t.Fatal("owner admission")
	}
	if os.Getenv("ARCLET_INSTANCE_STUDIO_PILOT") != "" {
		t.Run("native-studio", func(t *testing.T) {
			srv := httptest.NewServer(routes)
			defer srv.Close()
			args := []any{srv.URL, map[string]any{"device": p.Device, "token": p.Token, "slot": p.Slot},
				map[string]any{"device": q.Device, "token": q.Token, "slot": q.Slot}}
			data, _ := json.Marshal(args)
			cmd := execCommand(t, "python", "../tests/runtime_instance_studio.py")
			cmd.Stdin = bytes.NewReader(data)
			b, e := cmd.CombinedOutput()
			if e != nil || bytes.Count(b, []byte("INSTANCE_ONLINE")) != 2 ||
				!bytes.Contains(b, []byte("INSTANCE_TRANSFERRED")) || !bytes.Contains(b, []byte("INSTANCE_TIMEOUT_RETAINED")) || !bytes.Contains(b, []byte("INSTANCE_OLD_CONNECTION_RETAINED")) {
				t.Fatalf("Studio pilot: %v\n%s", e, b)
			}
		})
		return
	}

	var prep [2]result
	var wg sync.WaitGroup
	for i, a := range []request{p, q} {
		wg.Add(1)
		go func() { defer wg.Done(); prep[i] = client(a, "instancePrepare", "sector", "-128:-128", "", 200) }()
	}
	wg.Wait()
	if prep[0].Instance == nil || prep[1].Instance == nil || prep[0].Instance.ID != prep[1].Instance.ID || prep[0].Ticket != "" {
		t.Fatal("preparing one key spawned more than one generation or issued admission")
	}
	from := prep[0].Instance.ID
	a, b := client(p, "instanceJoin", "sector", "-128:-128", "", 200), client(q, "instanceJoin", "sector", "-128:-128", "", 200)
	if a.Lobby == nil || b.Lobby == nil || a.Lobby.Code != b.Lobby.Code || a.Ticket == b.Ticket {
		t.Fatal("wrong admissions")
	}
	open := func() *net.UDPConn {
		conn, e := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: h.local.socket.LocalAddr().(*net.UDPAddr).Port})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	ping := func(conn *net.UDPConn, ticket string, seq uint32) bool {
		k, e := hex.DecodeString(ticket)
		if e != nil || len(k) != 32 {
			t.Fatal("invalid ticket", e)
		}
		id := sha512.Sum512(k)
		var b [31]byte
		copy(b[:8], id[:8])
		le.PutUint32(b[8:], seq)
		b[12] = 1
		copy(b[15:], tag(k, b[:15]))
		conn.SetDeadline(time.Now().Add(time.Second))
		if _, e = conn.Write(b[:]); e != nil {
			return false
		}
		var reply [128]byte
		for {
			n, e := conn.Read(reply[:])
			if e != nil {
				return false
			}
			if n == 36 && reply[12] == 129 && bytes.Equal(reply[:8], id[:8]) && reply[19] == 1 {
				return true
			}
		}
	}
	ap, bp, dp := open(), open(), open()
	if !ping(ap, a.Ticket, 1) || !ping(bp, b.Ticket, 1) {
		t.Fatal("two real UDP players did not connect")
	}
	if got := client(p, "instanceJoin", "sector", "-128:-128", "", 200); got.Ticket != a.Ticket {
		t.Fatal("join retries must preserve a valid ticket")
	}
	client(q, "instanceTransfer", "sector", "β/zone", a.Lobby.Code, 403)
	to := client(p, "instanceTransfer", "sector", "β/zone", a.Lobby.Code, 200)
	if to.Instance == nil || to.Instance.ID == from || to.Ticket == "" || !ping(dp, to.Ticket, 1) || !ping(ap, a.Ticket, 2) {
		t.Fatal("target did not connect independently of the source")
	}
	client(p, "instancePrepare", "sector", "over limit", "", 429)
	v2 := 257
	different := p
	different.Version = &v2
	client(different, "instanceJoin", "sector", "-128:-128", "", 403)
	client(p, "sessionJoin", "sector", "", to.Lobby.Code, 409)
	act(instanceAdminInput{Action: "stop", ID: to.Instance.ID}, 200)
	client(p, "instanceJoin", "sector", "β/zone", "", 409)
	act(instanceAdminInput{Action: "restart", ID: to.Instance.ID}, 200)
	again := client(p, "instanceJoin", "sector", "β/zone", "", 200)
	if again.Instance == nil || again.Instance.ID != to.Instance.ID || again.Lobby.Code == to.Lobby.Code {
		t.Fatal("restart changed ID or kept old admission")
	}
	rr := act(instanceAdminInput{Action: "events", ID: again.Instance.ID}, 200)
	if !bytes.Contains(rr.Body.Bytes(), []byte("stopped")) || !bytes.Contains(rr.Body.Bytes(), []byte("started")) {
		t.Fatal(rr.Body.String())
	}
	act(instanceAdminInput{Action: "list"}, 200)
	h.shutdown()
	started = false
	replacement, e := beginHub(db, 0)
	if e != nil {
		t.Fatal(e)
	}
	h = replacement
	started = true
	if !h.startRuntimeManager(context.Background()) {
		t.Fatal("ownership lock not released")
	}
	routes = router(h)
	// Enforce durable identity after worker replacement (same DB, new VM and code).
	restored := client(p, "instanceJoin", "sector", "-128:-128", "", 200)
	if restored.Instance == nil || restored.Instance.ID != from || restored.Lobby.Code == a.Lobby.Code {
		t.Fatal("worker replacement lost desired state")
	}
}

func execCommand(t *testing.T, app string, args ...string) *exec.Cmd {
	t.Helper()
	return exec.CommandContext(t.Context(), app, args...)
}
