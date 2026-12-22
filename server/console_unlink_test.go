package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestConsoleUnlinkWebHTTP(t *testing.T) {
	dsn := os.Getenv("ARCLET_CONSOLE_UNLINK_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable local PostgreSQL")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = migrateFrom(t.Context(), db, "../migrations"); err != nil {
		t.Fatal(err)
	}
	h := identity(db, nil)
	call := func(op string, in request, cookie *http.Cookie, status int) (result, *http.Cookie) {
		t.Helper()
		wire, e := json.Marshal(in)
		if e != nil {
			t.Fatal(e)
		}
		req := httptest.NewRequest("POST", "/api/v1/id/"+op, bytes.NewReader(wire))
		req.SetPathValue("op", op)
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s/%s returned %d; expected %d", op, in.Action, rec.Code, status)
		}
		var v result
		if e := json.Unmarshal(rec.Body.Bytes(), &v); e != nil {
			t.Fatal(e)
		}
		for _, c := range rec.Result().Cookies() {
			if c.Name == cookieName {
				return v, c
			}
		}
		return v, nil
	}
	type person struct {
		nick string
		pwd  string
		web  *http.Cookie
	}
	newAccount := func() person {
		n, p := "Player"+secret(4), secret(10)
		_, c := call("register", request{Nick: n, Password: p}, nil, 200)
		return person{n, p, c}
	}
	login := func(p person, d string, slot int) request {
		token, _ := call("login", request{Nick: p.nick, Password: p.pwd, Device: d, Slot: slot}, nil, 200)
		return request{Device: d, Slot: slot, Token: token.Token}
	}
	a, b, c := newAccount(), newAccount(), newAccount()
	d, e := secret(32), secret(32)
	slot := 2
	selected := login(a, d, slot)
	guest := login(b, d, 1)
	second := login(a, e, 0)
	var number int64
	if err = db.QueryRow("SELECT number FROM consoles WHERE device=$1", digest(d)).Scan(&number); err != nil {
		t.Fatal(err)
	}
	// Two already-approved pairing requests for A on this device must not survive.
	var old []request
	for _, s := range []int{slot, 3} {
		v, _ := call("start", request{Device: d, Slot: s}, nil, 200)
		call("approve", request{Code: v.Code}, a.web, 200)
		old = append(old, request{Device: d, Slot: s, Ticket: v.Ticket, Nick: a.nick})
	}
	probe := request{Console: number, Action: "inspect"}
	call("console-unlink", probe, c.web, 401)
	call("console-unlink", probe, b.web, 401)
	probe.Device = d
	probe.Token = selected.Token
	probe.Slot = slot
	call("console-unlink", probe, nil, 401)
	probe = request{Console: number, Action: "inspect"}
	info, _ := call("console-unlink", probe, a.web, 200)
	if len(info.Items) != 1 || info.Items[0].Nick != b.nick {
		t.Fatal("missing eligible successor")
	}
	probe.Action = "confirm"
	call("console-unlink", probe, a.web, 409)
	call("me", selected, nil, 200)
	probe.Nick = b.nick
	call("console-unlink", probe, b.web, 401)
	call("console-unlink", probe, a.web, 200)
	call("me", selected, nil, 401)
	selected.Games = map[string]int64{}
	selected.Action = "home"
	call("sync", selected, nil, 401)
	for _, p := range old {
		call("finish", p, nil, 401)
	}
	check, _ := call("me", guest, nil, 200)
	if !check.Owner {
		t.Fatal("selected successor did not retain own session")
	}
	call("me", second, nil, 200)
	devs, _ := call("devices", request{}, a.web, 200)
	var list []struct{ Number int64 }
	if err = json.Unmarshal(devs.Devices, &list); err != nil || len(list) != 1 || list[0].Number == number {
		t.Fatal("incorrect console list after unlink")
	}
	// No auto-link: only a new code and explicit approval establish a new session.
	v, _ := call("start", request{Device: d, Slot: slot}, nil, 200)
	finish := request{Device: d, Slot: slot, Nick: a.nick, Ticket: v.Ticket}
	call("finish", finish, nil, 401)
	call("approve", request{Code: v.Code}, a.web, 200)
	fresh, _ := call("finish", finish, nil, 200)
	if len(fresh.Token) != 64 || strings.EqualFold(fresh.Token, selected.Token) {
		t.Fatal("expected a fresh session")
	}
	call("me", selected, nil, 401)
	call("me", request{Device: d, Slot: slot, Token: fresh.Token}, nil, 200)
	// The answer to a refused sign-in names the player to use instead.
	conflict := func(op string, in request, code string) {
		t.Helper()
		if v, _ := call(op, in, nil, 409); v.Code != code || v.Token != "" {
			t.Fatalf("%s: want conflict %q, got %q", op, code, v.Code)
		}
	}
	conflict("login", request{Nick: a.nick, Password: a.pwd, Device: d, Slot: 0}, "slot:2")
	conflict("login", request{Nick: a.nick, Password: a.pwd, Device: d, Slot: 1}, "slot:2")
	conflict("login", request{Nick: c.nick, Password: c.pwd, Device: d, Slot: 1}, "account")
	conflict("register", request{Nick: b.nick, Password: b.pwd, Device: d, Slot: 3}, "")
	pair, _ := call("start", request{Device: d, Slot: 0}, nil, 200)
	call("approve", request{Code: pair.Code}, a.web, 200)
	moved := request{Device: d, Slot: 0, Nick: a.nick, Ticket: pair.Ticket}
	conflict("finish", moved, "slot:2")
	moved.Slot = slot
	call("poll", moved, nil, 401)
	foreign := moved
	foreign.Device = e
	call("finish", foreign, nil, 401)
	fresh, _ = call("finish", moved, nil, 200)
	call("me", request{Device: d, Slot: slot, Token: fresh.Token}, nil, 200)
	call("finish", moved, nil, 401)
	// Single account on a different device: no successor required.
	var sole int64
	if err = db.QueryRow("SELECT number FROM consoles WHERE device=$1", digest(e)).Scan(&sole); err != nil {
		t.Fatal(err)
	}
	call("console-unlink", request{Console: sole, Action: "confirm"}, a.web, 200)
	call("me", second, nil, 401)
	call("me", guest, nil, 200)
	call("me", request{}, a.web, 200)
}
