package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(12 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out: " + what)
}

// secondNode adds a node over an in-process link, marked as reachable.
func secondNode(t *testing.T, h *hub, id int64) (*matchNode, *engine) {
	t.Helper()
	e, err := startEngine(0)
	if err != nil {
		t.Fatal(err)
	}
	n := &matchNode{id: id, name: "Second", host: "second.example", rooms: map[string]*match{}}
	h.mu.Lock()
	h.nodes[id] = n
	h.mu.Unlock()
	linkNode(t, h, n, e)
	return n, e
}

func linkNode(t *testing.T, h *hub, n *matchNode, e *engine) nodeLink {
	t.Helper()
	here, there := nodePipe()
	h.connect(n, here)
	go h.follow(n, here)
	go e.attach(there)
	eventually(t, "node ready", func() bool {
		n.mu.Lock()
		defer n.mu.Unlock()
		n.reachable = true
		return n.ready
	})
	return here
}

func relayRoom(t *testing.T, h *hub) *match {
	t.Helper()
	r := &match{config: &sessionConfig{capacity: 2}, room: lobbyView{Code: secret(6), Game: "demo", Version: 1}}
	if err := h.openRoom(r, roomSpec{}); err != nil {
		t.Fatal(err)
	}
	h.publishRoom(r)
	return r
}

func TestMatchesShareNodes(t *testing.T) {
	h, err := beginHub(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer h.shutdown()
	n, e := secondNode(t, h, 1)
	defer e.shutdown()
	count := map[int64]int{}
	var remote *match
	for range 4 {
		r := relayRoom(t, h)
		count[r.node.id]++
		if r.node == n {
			remote = r
		}
	}
	if count[0] != 2 || count[1] != 2 {
		t.Fatal("matches are not shared equally: ", count)
	}
	out := result{node: remote.node}
	if out.destination("main.example", 8788); out.MatchHost != "second.example" {
		t.Fatal(out.MatchHost)
	}

	// A player reaches the second node with the key the main server gave.
	s := &seat{player: 7, key: randomKey(), hash: []byte("x")}
	if err = h.admit(remote, s); err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: e.socket.LocalAddr().(*net.UDPAddr).Port})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	e.mu.RLock()
	var id uint64
	for route, r := range e.routes {
		if r.code == remote.room.Code {
			id = route
		}
	}
	e.mu.RUnlock()
	ping := make([]byte, 15)
	le.PutUint64(ping, id)
	le.PutUint32(ping[8:], 1)
	ping[12] = 1
	conn.Write(append(ping, tag(s.key, ping)...))
	connected := func() bool {
		remote.mu.Lock()
		defer remote.mu.Unlock()
		return remote.mask() == 1
	}
	eventually(t, "player connected", connected)

	// Emptying: nothing new arrives, the running match goes on.
	h.mu.Lock()
	n.draining = true
	h.mu.Unlock()
	for range 3 {
		if r := relayRoom(t, h); r.node == n {
			t.Fatal("a match went to a server that is being emptied")
		}
	}
	if remote.over.Load() || !connected() {
		t.Fatal("emptying ended a running match")
	}

	// The link breaks for a moment: the match survives, and one that ended
	// meanwhile is noticed.
	n.disconnect()
	eventually(t, "link broken", func() bool { n.mu.Lock(); defer n.mu.Unlock(); return n.link == nil })
	if h.admit(remote, &seat{player: 8, key: randomKey()}) != errNodeLost {
		t.Fatal("admission without a link")
	}
	linkNode(t, h, n, e)
	if remote.over.Load() || !connected() {
		t.Fatal("a short break ended the match")
	}

	// The server is gone: its matches end, new ones go elsewhere.
	h.loseRooms(n, nil)
	if !remote.over.Load() {
		t.Fatal("lost match still counts")
	}
	h.mu.RLock()
	left := h.rooms[remote.room.Code]
	h.mu.RUnlock()
	if left != nil || relayRoom(t, h).node.id != 0 {
		t.Fatal("lost server still in use")
	}
}

func TestNodeLimits(t *testing.T) {
	h, err := beginHub(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer h.shutdown()
	n, e := secondNode(t, h, 1)
	defer e.shutdown()
	n.mu.Lock()
	n.reachable = false
	n.mu.Unlock()
	if h.pick(false).id != 0 {
		t.Fatal("a server with a closed UDP port gets matches")
	}
	h.mu.Lock()
	h.nodes[0].draining = true
	h.mu.Unlock()
	if h.pick(false) != nil {
		t.Fatal("no server should be free")
	}
	n.mu.Lock()
	n.reachable = true
	n.mu.Unlock()
	for range maxRooms {
		relayRoom(t, h)
	}
	r := &match{config: &sessionConfig{capacity: 2}, room: lobbyView{Code: "more"}}
	if h.openRoom(r, roomSpec{}) != errQueueUnavailable {
		t.Fatal("a full server took a match")
	}
}

func TestMachineLoad(t *testing.T) {
	var m machineMeter
	if m.cpu([]byte("cpu  100 0 100 700 100 0 0 0 0 0\n")) != 0 {
		t.Fatal("the first reading has nothing to compare with")
	}
	if got := m.cpu([]byte("cpu  175 0 100 725 100 0 0 0 0 0\n")); got != 0.75 {
		t.Fatal(got)
	}
	used, total := machineMemory([]byte("MemTotal:  1000 kB\nMemFree: 10 kB\nMemAvailable:  400 kB\n"))
	if used != 600<<10 || total != 1000<<10 {
		t.Fatal(used, total)
	}
}

func TestNodeAddress(t *testing.T) {
	for host, want := range map[string]bool{"203.0.113.7": true, "eu1.example.com": true, "127.0.0.1": false, "0.0.0.0": false,
		"2001:db8::1": false, "x.cfargotunnel.com": false, "": false, "https://a.com": false, "a.com:8788": false} {
		if validNodeHost(host) != want {
			t.Error(host)
		}
	}
	for raw, want := range map[string]string{"https://arcletos.com/": "https://arcletos.com", "http://arcletos.com": "", "https://a.com/x": "", "arcletos.com": ""} {
		if got, err := nodeOrigin(raw); got != want || (err == nil) != (want != "") {
			t.Error(raw, got, err)
		}
	}
}

// TestMatchServerJoins runs the whole way of a new server: the administrator's
// code, the kept key, the WebSocket, the UDP check, a match, and removal.
func TestMatchServerJoins(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_SERVICES") != "1" {
		t.Skip("set ARCLET_ISOLATED_SERVICES=1 for the isolated PostgreSQL suite")
	}
	db := isolatedLoopbackBuildDB(t)
	h, err := beginHub(db, 0)
	if err != nil {
		t.Fatal(err)
	}
	stopped := false
	defer func() {
		if !stopped {
			h.shutdown()
		}
	}()
	if err = h.loadNodes(t.Context()); err != nil {
		t.Fatal(err)
	}
	go h.watchNodes()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/node/join", h.joinNode)
	mux.HandleFunc("GET /api/v1/node/link", h.nodeLinkHTTP)
	web := httptest.NewServer(mux)
	defer web.Close()
	var boss int64
	if err = db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES('Boss','','','') RETURNING id").Scan(&boss); err != nil {
		t.Fatal(err)
	}
	change := func(in request) (out result, err error) {
		tx, err := db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err = changeNode(t.Context(), tx, boss, in, &out); err != nil {
			return
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return out, h.serversAfter(t.Context(), "main.example", &out)
	}
	added, err := change(request{Action: "addServer", Text: "Second", Detail: "203.0.113.7"})
	if err != nil || !keyRE.MatchString(added.Value) {
		t.Fatal(added.Value, err)
	}
	id := *added.changedNode
	for _, in := range []request{{Action: "addServer", Text: "Again", Detail: "203.0.113.7"}, {Action: "addServer", Text: "", Detail: "203.0.113.8"},
		{Action: "removeServer"}, {Action: "serverCode"}, {Action: "drainServer", Job: 999, Operation: "drain"}} {
		if _, err = change(in); err == nil {
			t.Fatalf("accepted %+v", in)
		}
	}
	// Only a test may use the loopback address.
	if _, err = db.Exec("UPDATE match_nodes SET host='127.0.0.1' WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	view := func() nodeView {
		t.Helper()
		out, err := change(request{Action: "servers"})
		var all []nodeView
		if err != nil || json.Unmarshal(out.Admin, &all) != nil || all[0].State != "online" || all[0].Host != "main.example" {
			t.Fatal(string(out.Admin), err)
		}
		for _, v := range all {
			if v.ID == id {
				return v
			}
		}
		return nodeView{}
	}
	if view().State != "waiting" {
		t.Fatal(view())
	}

	dir := t.TempDir()
	file := filepath.Join(dir, "node.json")
	key, err := joinNetwork(t.Context(), file, web.URL, added.Value)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := joinNetwork(t.Context(), file, web.URL, ""); err != nil || again != key {
		t.Fatal("the key was not kept", err)
	}
	if _, err = joinNetwork(t.Context(), filepath.Join(dir, "other.json"), web.URL, added.Value); err == nil {
		t.Fatal("a code worked twice")
	}
	if view().State != "offline" {
		t.Fatal(view())
	}

	e, err := startEngine(matchPort)
	if err != nil {
		t.Fatal(err)
	}
	defer e.shutdown()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := &nodeClient{engine: e, id: key, boot: secret(16)}
	go c.run(ctx)
	eventually(t, "online and reachable by UDP", func() bool { return view().State == "online" })

	if _, err = change(request{Action: "drainServer", Operation: "drain"}); err != nil { // the main server
		t.Fatal(err)
	}
	r := relayRoom(t, h)
	if r.node.id != id {
		t.Fatal("the match did not go to the added server")
	}
	if err = h.admit(r, &seat{player: boss, key: randomKey(), hash: digest("none"), privateMatch: true}); err != nil {
		t.Fatal(err)
	}
	if v := view(); v.Rooms != 1 || len(v.Games) != 1 || v.Games[0].Game != "demo" {
		t.Fatalf("%+v", v)
	}
	if _, err = change(request{Action: "removeServer", Job: id}); err != nil {
		t.Fatal(err)
	}
	if !r.over.Load() || h.pick(false) != nil {
		t.Fatal("a removed server is still used")
	}
	eventually(t, "removed server ends its matches", func() bool { return len(e.all()) == 0 })
	var log int
	if err = db.QueryRow("SELECT count(*) FROM staff_log WHERE action IN ('addServer','drainServer','removeServer')").Scan(&log); err != nil || log != 3 {
		t.Fatal(log, err)
	}
	cancel()
	h.shutdown()
	stopped = true
}

// Rooms are opened one at a time, so a request that ran out of time must not
// keep waiting for the database.
func TestRoomStopsWithItsRequest(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_SERVICES") != "1" {
		t.Skip("set ARCLET_ISOLATED_SERVICES=1 for the isolated PostgreSQL suite")
	}
	db := isolatedLoopbackBuildDB(t)
	h, err := beginHub(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer h.shutdown()
	h.db = db
	busy, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Rollback()
	if _, err = busy.Exec("LOCK TABLE match_modules,service_builds"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- h.reserveLocked(ctx, &result{Lobby: &lobbyView{Code: secret(6), Game: "demo", Version: 1}, Ticket: secret(32),
			Capacity: 2, config: &sessionConfig{capacity: 2, mode: "wasm"}}, "wasm", true)
	}()
	select {
	case err = <-done:
		if err == nil || ctx.Err() == nil {
			t.Fatal("the room did not wait for its module: ", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the request outlived its deadline")
	}
}
