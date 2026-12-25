package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// revision is the source revision of this build, set by the image build.
var revision string

// matchNode is one server that runs matches, seen from the main server. Node 0
// is the main server itself.
type matchNode struct {
	id       int64
	name     string            // guarded by hub.mu, as are the next three
	host     string            // where consoles send UDP; empty for node 0, see MATCH_HOST
	draining bool              // takes no new matches
	rooms    map[string]*match // all rooms the node runs

	mu        sync.Mutex
	link      nodeLink
	ready     bool // it has told which rooms it runs
	boot      string
	version   string
	protocol  int
	load      nodeLoad
	loadAt    time.Time
	reachable bool // a UDP packet has recently got through
	probe     []byte
	missed    int
	last      int64
	pending   map[int64]chan error
	lost      *time.Timer
}

func (n *matchNode) order(f frame) bool {
	n.mu.Lock()
	l := n.link
	n.mu.Unlock()
	return l != nil && l.offer(f)
}
func (h *hub) order(n *matchNode, f frame) bool { return n.order(f) }

// call waits for the node's answer. After errNodeLost the node may still have
// done what was asked.
func (h *hub) call(n *matchNode, f frame) error {
	answer := make(chan error, 1)
	n.mu.Lock()
	if n.link == nil {
		n.mu.Unlock()
		return errNodeLost
	}
	n.last++
	f.ID = n.last
	if n.pending == nil {
		n.pending = map[int64]chan error{}
	}
	n.pending[f.ID] = answer
	l := n.link
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(n.pending, f.ID)
		n.mu.Unlock()
	}()
	if !l.offer(f) {
		return errNodeLost
	}
	limit := time.NewTimer(nodeCallLimit)
	defer limit.Stop()
	select {
	case err := <-answer:
		return err
	case <-limit.C:
		return errNodeLost
	}
}

// pick returns the node for a new room: alive, reachable, not being emptied and
// with the fewest rooms. A machine that is already busy comes last.
func (h *hub) pick(instance bool) *matchNode {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var best *matchNode
	var least float64
	for id, n := range h.nodes {
		if n.draining || len(n.rooms) >= maxRooms {
			continue
		}
		if instance {
			count := 0
			for _, r := range n.rooms {
				if r.instance != nil {
					count++
				}
			}
			if count >= nodeInstanceLimit {
				continue
			}
		}
		n.mu.Lock()
		usable, cost := n.ready && (id == 0 || n.reachable), float64(len(n.rooms))
		if n.load.CPU > 0.8 {
			cost += maxRooms
		}
		n.mu.Unlock()
		if usable && (best == nil || cost < least || cost == least && id < best.id) {
			best, least = n, cost
		}
	}
	return best
}

// destination is where the console of an admitted player connects.
func (r *result) destination(host string, port int) {
	r.MatchHost, r.MatchPort = host, port
	if r.node != nil && r.node.id != 0 {
		r.MatchHost = r.node.host
	}
}

func (h *hub) connect(n *matchNode, l nodeLink) {
	n.mu.Lock()
	if n.link != nil {
		n.link.close()
	}
	if n.lost != nil {
		n.lost.Stop()
		n.lost = nil
	}
	n.link, n.ready, n.reachable, n.missed, n.probe = l, false, false, 0, nil
	n.loadAt = time.Now()
	n.mu.Unlock()
	h.syncSampling()
}

func (n *matchNode) disconnect() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link != nil {
		n.link.close()
	}
}

// follow handles what a node reports until its link breaks. Its matches then
// have a moment to be found again before they count as lost.
func (h *hub) follow(n *matchNode, l nodeLink) {
	for {
		f, ok := l.next()
		if !ok {
			break
		}
		h.receive(n, f)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link != l {
		return // already connected again
	}
	n.link, n.ready = nil, false
	for id, answer := range n.pending {
		answer <- errNodeLost
		delete(n.pending, id)
	}
	n.lost = time.AfterFunc(nodeGrace, func() {
		n.mu.Lock()
		gone := n.link == nil
		n.mu.Unlock()
		if gone {
			h.loseRooms(n, nil)
		}
	})
}

// loseRooms ends the matches that a node no longer runs.
func (h *hub) loseRooms(n *matchNode, kept map[string]bool) {
	var lost []*match
	h.mu.RLock()
	for code, r := range n.rooms {
		if !kept[code] {
			lost = append(lost, r)
		}
	}
	h.mu.RUnlock()
	for _, r := range lost {
		h.ended(n, r, errNodeLost, false)
	}
}

func (h *hub) receive(n *matchNode, f frame) {
	switch f.Kind {
	case "reply":
		n.mu.Lock()
		answer := n.pending[f.ID]
		delete(n.pending, f.ID)
		n.mu.Unlock()
		if answer != nil {
			answer <- nodeError(f.Error)
		}
		return
	case "load":
		if f.Load != nil {
			n.mu.Lock()
			n.load, n.loadAt = *f.Load, time.Now()
			n.mu.Unlock()
		}
		return
	case "probed":
		n.mu.Lock()
		if n.probe != nil && equal(f.Data, n.probe) {
			n.reachable, n.missed, n.probe = true, 0, nil
		}
		n.mu.Unlock()
		return
	case "snapshot":
		kept := map[string]bool{}
		h.mu.RLock()
		for _, code := range f.Rooms {
			if n.rooms[code] != nil {
				kept[code] = true
			} else {
				defer h.order(n, frame{Kind: "stop", Room: code})
			}
		}
		h.mu.RUnlock()
		h.loseRooms(n, kept)
		n.mu.Lock()
		n.ready = true
		n.mu.Unlock()
		return
	}
	h.mu.RLock()
	r := n.rooms[f.Room]
	h.mu.RUnlock()
	if r == nil {
		return
	}
	switch f.Kind {
	case "state":
		if f.State != nil {
			h.mirror(n, r, *f.State)
		}
	case "use":
		if u := f.Use; u != nil {
			r.mu.Lock()
			r.spent = u.Spent
			r.mu.Unlock()
			h.recordRoomUsage(r, 0, consumption{in: u.In, out: u.Out, calls: u.Calls, cpu: u.CPU, reads: u.Reads, writes: u.Writes})
		}
	case "cloud":
		go h.answerMatch(n, r, f)
	case "point":
		if f.Point != nil {
			h.profiles.add(r.serviceBuild, *f.Point)
		}
	case "closed":
		h.ended(n, r, nodeError(f.Error), f.Failed)
	}
}

func (h *hub) syncSampling() {
	h.samplingMu.Lock()
	defer h.samplingMu.Unlock()
	on := h.profiles.enabled.Load()
	h.mu.RLock()
	nodes := make([]*matchNode, 0, len(h.nodes))
	for _, n := range h.nodes {
		nodes = append(nodes, n)
	}
	h.mu.RUnlock()
	for _, n := range nodes {
		n.order(frame{Kind: "sampling", On: on})
	}
}

// watchNodes keeps links alive and checks that UDP packets get through to every
// other server: a closed port is the likeliest mistake when one is added.
func (h *hub) watchNodes() {
	ticks := time.NewTicker(5 * time.Second)
	defer ticks.Stop()
	for round := 0; ; round++ {
		select {
		case <-h.stop:
			return
		case <-ticks.C:
		}
		h.mu.RLock()
		for id, n := range h.nodes {
			if id == 0 {
				continue
			}
			n.order(frame{Kind: "ping"})
			n.mu.Lock()
			due := n.ready && (!n.reachable || round%4 == 0)
			n.mu.Unlock()
			if due {
				go h.probeNode(n, n.host)
			}
		}
		h.mu.RUnlock()
	}
}

func (h *hub) probeNode(n *matchNode, host string) {
	addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(host, strconv.Itoa(matchPort)))
	probe := make([]byte, 40)
	rand.Read(probe)
	n.mu.Lock()
	if n.probe != nil || err != nil {
		if n.missed++; n.missed >= 3 {
			n.reachable = false
		}
	}
	n.probe = probe
	n.mu.Unlock()
	if err != nil || !n.order(frame{Kind: "probe", Data: probe}) {
		return
	}
	for range 3 { // the order travels another way and may be slower
		time.Sleep(400 * time.Millisecond)
		h.local.socket.WriteToUDP(probe, addr)
	}
}

// loadNodes reads the added servers when the main server starts. They connect
// by themselves.
func (h *hub) loadNodes(ctx context.Context) error {
	rows, err := h.db.QueryContext(ctx, "SELECT id FROM match_nodes")
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err = h.refreshNode(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// refreshNode takes over a server's settings from the database. A server that
// was removed there loses its link and its matches.
func (h *hub) refreshNode(ctx context.Context, id int64) (*matchNode, error) {
	var name, host string
	var draining bool
	err := h.db.QueryRowContext(ctx, "SELECT name,host,draining FROM match_nodes WHERE id=$1", id).Scan(&name, &host, &draining)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	h.mu.Lock()
	n := h.nodes[id]
	if err == sql.ErrNoRows {
		delete(h.nodes, id)
		h.mu.Unlock()
		if n != nil {
			h.loseRooms(n, nil)
			n.disconnect()
		}
		return nil, nil
	}
	if n == nil {
		n = &matchNode{id: id, rooms: map[string]*match{}}
		h.nodes[id] = n
	}
	moved := n.host != host
	n.name, n.host, n.draining = name, host, draining
	h.mu.Unlock()
	if moved {
		n.mu.Lock()
		n.reachable, n.probe, n.missed = false, nil, 0
		n.mu.Unlock()
	}
	return n, nil
}

// joinNode changes a one-time code into the key of a server.
func (h *hub) joinNode(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in struct {
		Code string `json:"code"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
	d.DisallowUnknownFields()
	if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Origin") != "" || d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF || !keyRE.MatchString(in.Code) {
		http.Error(w, "invalid request", 400)
		return
	}
	if !h.joins.allow("join", 60) {
		http.Error(w, "busy", 429)
		return
	}
	key := secret(32)
	var id int64
	err := h.db.QueryRowContext(r.Context(), `UPDATE match_nodes SET key_digest=$2,join_digest=NULL,join_until=NULL,joined_at=now()
	 WHERE join_digest=$1 AND join_until>now() RETURNING id`, digest(in.Code), digest(key)).Scan(&id)
	if err == sql.ErrNoRows {
		http.Error(w, "this code was already used or has expired", 403)
		return
	}
	if err != nil {
		http.Error(w, "unavailable", 503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"key": key})
}

// nodeLinkHTTP accepts the lasting connection of a server.
func (h *hub) nodeLinkHTTP(w http.ResponseWriter, r *http.Request) {
	key := cliBearer(r)
	if key == "" || r.Header.Get("Origin") != "" {
		http.Error(w, "denied", 401)
		return
	}
	var id int64
	err := h.db.QueryRowContext(r.Context(), "SELECT id FROM match_nodes WHERE key_digest=$1", digest(key)).Scan(&id)
	if err == sql.ErrNoRows {
		http.Error(w, "denied", 401)
		return
	}
	if err != nil {
		http.Error(w, "unavailable", 503)
		return
	}
	n, err := h.refreshNode(r.Context(), id)
	if err != nil || n == nil {
		http.Error(w, "unavailable", 503)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	l := newSocketLink(conn, 1<<20)
	defer l.close()
	f, ok := l.next()
	if !ok || f.Kind != "hello" || f.Hello == nil {
		return
	}
	select {
	case <-h.stop:
		return
	default:
	}
	hello := f.Hello
	n.mu.Lock()
	again := n.boot == hello.Boot && hello.Hub == h.boot
	n.boot, n.version, n.protocol = hello.Boot, hello.Version[:min(len(hello.Version), 40)], hello.Protocol
	n.loadAt = time.Now()
	n.mu.Unlock()
	l.offer(frame{Kind: "welcome", Hello: &nodeHello{Protocol: nodeProtocol, Version: revision, Hub: h.boot}})
	if hello.Protocol != nodeProtocol {
		h.loseRooms(n, nil)
		time.Sleep(time.Second) // let the answer leave
		return
	}
	if !again {
		h.loseRooms(n, nil)
	}
	h.connect(n, l)
	log.Printf("match server %d connected", id)
	h.follow(n, l)
	log.Printf("match server %d disconnected", id)
}

// newJoinCode allows one server to join within half an hour.
func newJoinCode(ctx context.Context, tx *sql.Tx, id int64) (string, error) {
	code := hex.EncodeToString(randomKey())
	_, err := tx.ExecContext(ctx, "UPDATE match_nodes SET join_digest=$2,join_until=now()+interval '30 minutes' WHERE id=$1", id, digest(code))
	return code, err
}
