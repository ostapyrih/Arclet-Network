package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"log"
	"math/bits"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

// seat is a player admitted to a match. The node that runs the match decides
// whether the seat still has its key and a connection.
type seat struct {
	admission    int64
	player       int64
	hash         []byte // of the sign-in or lease that opened the seat
	privateMatch bool
	key          []byte
	keyed        bool // the key still opens the seat
	connected    bool
	placed       bool // the node has reported it
}

// ticket is the key while it can still be used to connect.
func (s *seat) ticket() []byte {
	if !s.keyed {
		return nil
	}
	return s.key
}

// match is the main server's view of a room on a node: who may be in it and
// what it is for. Its seats follow what the node reports.
type match struct {
	node         *matchNode
	serviceBuild serviceBuildKey // immutable; zero only for the legacy worker namespace
	privateMatch bool
	publicMatch  bool
	instance     *liveInstance
	queued       bool
	wasm         bool
	config       *sessionConfig
	sealed       bool
	room         lobbyView
	players      [maxPlayers]*seat
	grants       map[int64]*seat // by admission, also those the node has yet to report
	spent        int64           // milliseconds of the module's current second
	mu           sync.Mutex
	closed       bool
	over         atomic.Bool // its node no longer runs it
	discarded    atomic.Bool // never became reachable
	cloudMu      sync.Mutex
	data         *clouddata.ModuleData
}

type hub struct {
	profiles       runtimeProfiles
	runtimeUsage   scopedRuntimeMeter
	servicePlay    serviceRunLeases
	privatePlay    privateMatchLeases
	runtimeHealthy atomic.Bool
	usage          meter
	stop           chan struct{}
	active         sync.WaitGroup
	creation       sync.Mutex
	mu             sync.RWMutex
	db             *sql.DB
	cloud          atomic.Pointer[gameCloudConfig] // nil until Cloud Data is mounted
	cloudSlots     chan struct{}
	rooms          map[string]*match // matches that players can reach
	nodes          map[int64]*matchNode
	local          *engine
	boot           string
	admissions     atomic.Int64
	samplingMu     sync.Mutex
	joins          limiter
}

// beginHub starts the main server's side of matches and its own node.
func beginHub(db *sql.DB, port int) (*hub, error) {
	local, err := startEngine(port)
	if err != nil {
		return nil, err
	}
	h := &hub{stop: make(chan struct{}), db: db, cloudSlots: make(chan struct{}, 4), rooms: map[string]*match{},
		nodes: map[int64]*matchNode{}, local: local, boot: secret(16)}
	h.profiles.changed = func() { go h.syncSampling() }
	n := &matchNode{name: "Main server", rooms: map[string]*match{}, protocol: nodeProtocol, version: revision}
	h.nodes[0] = n
	here, there := nodePipe()
	go local.attach(there)
	h.connect(n, here)
	for !n.ready { // its first words come at once
		if f, ok := here.next(); ok {
			h.receive(n, f)
		}
	}
	go h.follow(n, here)
	if db != nil {
		h.active.Add(2)
		go h.collect()
		go h.police()
	}
	return h, nil
}

func (r *match) mask() uint32 {
	var mask uint32
	for i, s := range r.players {
		if s != nil && s.connected {
			mask |= 1 << i
		}
	}
	return mask
}

// openRoom starts a room on the least loaded node. Players cannot reach it
// until the caller adds it to h.rooms.
func (h *hub) openRoom(r *match, spec roomSpec) error {
	n := h.pick(r.instance != nil)
	if n == nil {
		return errQueueUnavailable
	}
	r.node = n
	r.wasm = len(spec.Module) > 0
	spec.Seats = r.config.capacity
	spec.Queued = r.queued
	spec.Cloud = h.db != nil
	if r.grants == nil {
		r.grants = map[int64]*seat{}
	}
	h.active.Add(1)
	h.mu.Lock()
	n.rooms[r.room.Code] = r
	h.mu.Unlock()
	err := h.call(n, frame{Kind: "open", Room: r.room.Code, Spec: &spec})
	if err != nil {
		r.discarded.Store(true)
		h.ended(n, r, err, false)
		if err == errNodeLost {
			h.order(n, frame{Kind: "stop", Room: r.room.Code})
		}
	}
	return err
}

func (h *hub) publishRoom(r *match) {
	h.mu.Lock()
	h.rooms[r.room.Code] = r
	h.mu.Unlock()
	if r.over.Load() { // it ended before anybody could reach it
		h.mu.Lock()
		delete(h.rooms, r.room.Code)
		h.mu.Unlock()
	}
}

// discardRoom drops a room that was opened for a change which did not happen.
func (h *hub) discardRoom(r *match) {
	r.discarded.Store(true)
	h.stopRoom(r, asleep)
}

func (h *hub) stopRoom(r *match, cause error) {
	h.order(r.node, frame{Kind: "stop", Room: r.room.Code, Error: nodeErrorName(cause)})
}

// admit gives a player a place and a key on the node.
func (h *hub) admit(r *match, s *seat) error {
	s.admission = h.admissions.Add(1)
	r.mu.Lock()
	r.grants[s.admission] = s
	r.mu.Unlock()
	err := h.call(r.node, frame{Kind: "admit", Room: r.room.Code, Admission: s.admission, Player: s.player, Data: s.key})
	if err != nil {
		r.mu.Lock()
		delete(r.grants, s.admission)
		r.mu.Unlock()
		if err == errNodeLost {
			h.order(r.node, frame{Kind: "drop", Room: r.room.Code, Admission: s.admission})
		}
	}
	return err
}

func (h *hub) dropSeat(r *match, s *seat) error {
	return h.call(r.node, frame{Kind: "drop", Room: r.room.Code, Admission: s.admission})
}

// reserveLocked runs under h.creation, so ctx must have a deadline: a database
// that does not answer would hold up every other room.
func (h *hub) reserveLocked(ctx context.Context, reply *result, mode string, create bool) error {
	room := reply.Lobby
	key, err := hex.DecodeString(reply.Ticket)
	if err != nil || len(key) != 32 || room == nil || reply.config == nil ||
		reply.Capacity < 1 || reply.Capacity > maxPlayers || (mode != "relay" && mode != "wasm") {
		return errConflict
	}
	select {
	case <-h.stop:
		return errConflict
	default:
	}
	h.mu.RLock()
	r := h.rooms[room.Code]
	h.mu.RUnlock()
	var scope serviceBuildKey
	if reply.launch != nil {
		scope = reply.launch.Build
		if !scope.valid() || scope.Game != room.Game || scope.Version != room.Version ||
			!h.servicePlay.active(reply.session, reply.player, scope, time.Now()) {
			return errDenied
		}
	}
	created := r == nil
	if created {
		if !create {
			return errConflict
		}
		r = &match{serviceBuild: scope, config: reply.config, room: *room, privateMatch: reply.privateMatch}
		var spec roomSpec
		if mode == "wasm" {
			if scope.Environment != "" {
				b, e := loadServiceBuild(ctx, h.db, scope)
				if e != nil {
					return e
				}
				spec.Module = b.WASM
			} else if err = h.db.QueryRowContext(ctx, "SELECT wasm FROM match_modules WHERE game=$1 AND version=$2", room.Game, room.Version).Scan(&spec.Module); err != nil {
				return err
			}
			if len(spec.Module) == 0 {
				return invalidModule
			}
		}
		if err = h.openRoom(r, spec); err != nil {
			return err
		}
	}
	r.mu.Lock()
	refused := r.closed || r.serviceBuild != scope || r.privateMatch != reply.privateMatch || r.config != reply.config || r.wasm != (mode == "wasm") || r.room.Game != room.Game || r.room.Version != room.Version
	r.mu.Unlock()
	if refused {
		if created {
			h.discardRoom(r)
		}
		return errConflict
	}
	if err = h.admit(r, &seat{key: key, hash: reply.session, privateMatch: reply.privateMatch, player: reply.player}); err != nil {
		if created {
			h.discardRoom(r)
		}
		return err
	}
	if created {
		h.publishRoom(r)
	}
	reply.node = r.node
	return nil
}

func randomKey() []byte {
	key := make([]byte, 32)
	rand.Read(key)
	return key
}

// mirror applies what a node says about the seats of its room.
func (h *hub) mirror(n *matchNode, r *match, state roomState) {
	var unknown []int64
	r.mu.Lock()
	before := bits.OnesCount32(r.mask())
	r.players = [maxPlayers]*seat{}
	here := map[int64]bool{}
	for _, now := range state.Seats {
		s := r.grants[now.Admission]
		if now.Position < 0 || now.Position >= maxPlayers || s == nil {
			unknown = append(unknown, now.Admission)
			continue
		}
		s.keyed, s.connected, s.placed = now.Keyed, now.Connected, true
		r.players[now.Position], here[now.Admission] = s, true
	}
	for id, s := range r.grants {
		if s.placed && !here[id] {
			delete(r.grants, id)
		}
	}
	r.sealed = state.Sealed
	r.closed = r.closed || state.Closing
	change := bits.OnesCount32(r.mask()) - before
	r.mu.Unlock()
	if change != 0 {
		h.recordRoomUsage(r, change, consumption{})
	}
	for _, id := range unknown { // its admission was given up here
		h.order(n, frame{Kind: "drop", Room: r.room.Code, Admission: id})
	}
}

// ended forgets a room once, whether its node closed it or was lost with it.
func (h *hub) ended(n *matchNode, r *match, cause error, failed bool) {
	if r.over.Swap(true) {
		return
	}
	r.mu.Lock()
	r.closed = true
	connected := bits.OnesCount32(r.mask())
	r.players = [maxPlayers]*seat{}
	r.mu.Unlock()
	if connected != 0 {
		h.recordRoomUsage(r, -connected, consumption{})
	}
	if failed {
		kind := "match"
		if r.instance != nil {
			kind = "instance"
		}
		if r.serviceBuild.Environment == "" {
			reportFailure(r.room.Game, r.room.Version, kind, cause)
		}
		log.Printf("game %s stopped: %v", r.room.Game, cause)
	}
	finish := func() {
		h.mu.Lock()
		delete(n.rooms, r.room.Code)
		if h.rooms[r.room.Code] == r {
			delete(h.rooms, r.room.Code)
		}
		h.mu.Unlock()
		if r.instance != nil {
			close(r.instance.done)
		}
		h.active.Done()
	}
	if r.instance == nil || r.discarded.Load() {
		finish()
		return
	}
	go func() { // the database must not hold up the node's other rooms
		h.instanceExit(r, cause)
		finish()
	}()
}

// police closes the seats of players who lost the right to play: leases expire
// here at once, sign-ins are looked up every five seconds.
func (h *hub) police() {
	defer h.active.Done()
	ticks := time.NewTicker(250 * time.Millisecond)
	defer ticks.Stop()
	lookup := time.Now()
	for {
		select {
		case <-h.stop:
			return
		case <-ticks.C:
		}
		now := time.Now()
		h.revoke(func(r *match, s *seat) bool { return !h.roomSeatActive(r, s, now) })
		if now.Sub(lookup) >= 5*time.Second {
			lookup = now
			h.revokeSignedOut()
		}
	}
}

func (h *hub) allRooms() []*match {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var rooms []*match
	for _, n := range h.nodes {
		for _, r := range n.rooms {
			rooms = append(rooms, r)
		}
	}
	return rooms
}

// seated runs visit for every taken place, under the lock of its room.
func (r *match) seated(visit func(*seat)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.players {
		if s != nil {
			visit(s)
		}
	}
}

func (h *hub) revoke(gone func(*match, *seat) bool) {
	for _, r := range h.allRooms() {
		var drop []int64
		r.seated(func(s *seat) {
			if gone(r, s) {
				drop = append(drop, s.admission)
			}
		})
		for _, id := range drop {
			h.order(r.node, frame{Kind: "drop", Room: r.room.Code, Admission: id})
		}
	}
}

// revokeSignedOut skips a round when the database does not answer: a sign-out
// cannot happen without it either.
func (h *hub) revokeSignedOut() {
	type signIn struct {
		hash   string
		player int64
	}
	ordinary := func(r *match, s *seat) bool { return !s.privateMatch && r.serviceBuild.Environment == "" }
	var hashes [][]byte
	for _, r := range h.allRooms() {
		r.seated(func(s *seat) {
			if ordinary(r, s) {
				hashes = append(hashes, s.hash)
			}
		})
	}
	if len(hashes) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rows, err := h.db.QueryContext(ctx, "SELECT digest,account_id FROM sessions WHERE digest=ANY($1::bytea[]) AND expires>now()", pq.ByteaArray(hashes))
	if err != nil {
		return
	}
	defer rows.Close()
	asked, valid := map[string]bool{}, map[signIn]bool{}
	for _, hash := range hashes {
		asked[string(hash)] = true
	}
	for rows.Next() {
		var hash []byte
		var player int64
		if rows.Scan(&hash, &player) != nil {
			return
		}
		valid[signIn{string(hash), player}] = true
	}
	if rows.Err() != nil {
		return
	}
	h.revoke(func(r *match, s *seat) bool {
		return ordinary(r, s) && asked[string(s.hash)] && !valid[signIn{string(s.hash), s.player}]
	})
}

func (h *hub) shutdown() {
	h.creation.Lock()
	close(h.stop)
	h.creation.Unlock()
	for _, r := range h.allRooms() {
		h.stopRoom(r, asleep)
	}
	finished := make(chan struct{})
	go func() { h.active.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(8 * time.Second):
		log.Print("some matches did not end in time")
	}
	h.mu.RLock()
	for _, n := range h.nodes {
		n.disconnect()
	}
	h.mu.RUnlock()
	h.local.shutdown()
	if h.db != nil {
		if e := h.runtimeUsage.flush(h.db); e != nil {
			log.Print("Runtime usage shutdown checkpoint failed")
		}
		if err := h.usage.flush(h.db); err != nil {
			log.Print("usage shutdown checkpoint failed")
		}
	}
}
