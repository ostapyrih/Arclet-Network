package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"errors"
	"log"
	"math/bits"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const maxPlayers = 32
const maxRooms = 64
const packetLimit = 230
const idleLimit = 15 * time.Second
const tickPeriod = 100 * time.Millisecond

var asleep = errors.New("empty session")

type packet struct {
	entered time.Time
	addr    *net.UDPAddr
	data    []byte
}
type seat struct {
	privateMatch bool
	player       int64
	key          []byte
	hash         []byte
	id           uint64
	addr         *net.UDPAddr
	last         time.Time
	in, out      uint32
	received     int
}
type match struct {
	profileIn, profileOut int64
	entered               time.Time
	serviceBuild          serviceBuildKey // immutable; zero only for the legacy worker namespace
	privateMatch          bool
	publicMatch           bool
	instance              *liveInstance
	queued                bool
	readyBy               time.Time
	config                *sessionConfig
	sealed                bool
	saved                 []byte
	room                  lobbyView
	players               [maxPlayers]*seat
	queue                 chan packet
	machine               *vm
	mu                    sync.Mutex
	closed                bool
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
	socket         *net.UDPConn
	rooms          map[string]*match
	routes         map[uint64]*match
}

func beginHub(db *sql.DB, port int) (*hub, error) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: port})
	if err != nil {
		return nil, err
	}
	h := &hub{stop: make(chan struct{}), db: db, socket: conn, rooms: map[string]*match{}, routes: map[uint64]*match{}}
	if db != nil {
		h.active.Add(1)
		go h.collect()
	}
	go h.listen()
	return h, nil
}
func (h *hub) listen() {
	var buf [512]byte
	for {
		n, addr, err := h.socket.ReadFromUDP(buf[:])
		if err != nil {
			return
		}
		if n < 31 || n > 31+packetLimit {
			continue
		}
		h.mu.RLock()
		r := h.routes[le.Uint64(buf[:8])]
		h.mu.RUnlock()
		if r != nil {
			var entered time.Time
			if h.sampling(r) {
				entered = time.Now()
			}
			select {
			case r.queue <- packet{entered, addr, append([]byte(nil), buf[:n]...)}:
			default:
			}
		}
	}
}

func (h *hub) reserveLocked(reply *result, mode string, create bool) error {
	room := reply.Lobby
	pos := -1
	key, err := hex.DecodeString(reply.Ticket)
	if err != nil || len(key) != 32 || room == nil || reply.config == nil ||
		reply.Capacity < 1 || reply.Capacity > maxPlayers || (mode != "relay" && mode != "wasm") {
		return errConflict
	}
	fingerprint := sha512.Sum512(key)
	id := le.Uint64(fingerprint[:8])
	select {
	case <-h.stop:
		return errConflict
	default:
	}
	h.mu.RLock()
	r := h.rooms[room.Code]
	full := len(h.rooms) >= maxRooms
	h.mu.RUnlock()
	var scope serviceBuildKey
	if reply.launch != nil {
		scope = reply.launch.Build
		if !scope.valid() || scope.Game != room.Game || scope.Version != room.Version ||
			!h.servicePlay.active(reply.session, reply.player, scope, time.Now()) {
			return errDenied
		}
	}
	if r == nil {
		if full || !create {
			return errConflict
		}
		r = &match{serviceBuild: scope, config: reply.config, room: *room, queue: make(chan packet, 96)}
		if mode == "wasm" {
			var code []byte
			if scope.Environment != "" {
				b, e := loadServiceBuild(context.Background(), h.db, scope)
				if e != nil {
					return e
				}
				code = b.WASM
			} else if err = h.db.QueryRow("SELECT wasm FROM match_modules WHERE game=$1 AND version=$2", room.Game, room.Version).Scan(&code); err != nil {
				return err
			}
			if r.machine, err = newVM(code); err != nil {
				return err
			}
		}
		if r.machine != nil {
			r.machine.measure = func(cost time.Duration) { h.recordRoomUsage(r, 0, consumption{calls: 1, cpu: int64(cost)}) }
		}
		if r.machine != nil && r.config != nil {
			r.machine.persistent = true
			if err = r.machine.hook("arc_init", uint64(reply.Capacity)); err != nil {
				r.machine.close()
				return err
			}
		}
		h.mu.Lock()
		h.rooms[room.Code] = r
		h.mu.Unlock()
		h.active.Add(1)
		go h.run(r)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.serviceBuild != scope || r.privateMatch != reply.privateMatch || r.config != reply.config || (r.machine != nil) != (mode == "wasm") || r.room.Game != room.Game || r.room.Version != room.Version {
		return errConflict
	}
	for i, s := range r.players[:reply.Capacity] {
		if s == nil && pos < 0 {
			pos = i
		}
		if s != nil && s.player == reply.player {
			pos = i
			break
		}
	}
	if pos < 0 {
		return errConflict
	}
	if r.config != nil && r.machine != nil && r.players[pos] == nil {
		if err = h.loadAdmission(r, reply.player); err != nil {
			return err
		}
		if err = r.machine.hook("arc_accept", uint64(reply.player), uint64(pos)); err != nil {
			return err
		}
	}
	if old := r.players[pos]; old != nil {
		if old.addr != nil {
			h.send(r, old, 3, byte(pos), nil)
		}
		if err = h.drop(r, pos); err != nil {
			return err
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	r.players[pos] = &seat{id: id, key: key, hash: reply.session, privateMatch: reply.privateMatch, last: time.Now(), player: reply.player}
	h.routes[id] = r
	return nil
}

func tag(key, b []byte) []byte {
	mac := hmac.New(sha512.New, key)
	mac.Write(b)
	return mac.Sum(nil)[:16]
}

func (r *match) mask() uint32 {
	var mask uint32
	for i, s := range r.players {
		if s != nil && s.addr != nil {
			mask |= 1 << i
		}
	}
	return mask
}

func (h *hub) send(r *match, s *seat, kind, src byte, payload []byte) {
	var buf [261]byte
	le.PutUint64(buf[:8], s.id)
	s.out++
	le.PutUint32(buf[8:], s.out)
	buf[12], buf[13], buf[14] = kind|128, src, byte(r.mask())
	n := 15 + copy(buf[15:], payload)
	copy(buf[n:], tag(s.key, buf[:n]))
	if sent, err := h.socket.WriteToUDP(buf[:n+16], s.addr); err == nil {
		h.recordRoomUsage(r, 0, consumption{out: int64(sent)})
	}
}

func (h *hub) dispatch(r *match, kind, src int, data []byte) error {
	target := -1
	if r.machine != nil {
		var err error
		measure := h.sampling(r)
		var start time.Time
		if measure {
			start = time.Now()
		}
		data, err = r.machine.call(kind, src, data)
		if measure {
			h.sample(r, [...]string{"", "join", "packet", "tick", "leave", "stop"}[kind], time.Since(start), err != nil && err != asleep)
		}
		if err != nil {
			return err
		}
		target = r.machine.target
		src = 255
	}
	if len(data) > 0 {
		for i, s := range r.players {
			if (target < 0 || i == target) && i != src && s != nil && s.addr != nil &&
				h.roomSeatActive(r, s, time.Now()) {
				h.send(r, s, 2, byte(src), data)
			}
		}
	}
	return nil
}

func (h *hub) handle(r *match, p packet, now time.Time) error {
	b := p.data
	id := le.Uint64(b)
	for i, s := range r.players {
		if s == nil || s.key == nil || s.id != id {
			continue
		}
		if !h.roomSeatActive(r, s, now) {
			return h.drop(r, i)
		}
		// At most eight authenticated or malformed attempts per seat per tick.
		if s.received >= 8 {
			return nil
		}
		s.received++
		seq := le.Uint32(b[8:])
		n := len(b) - 16
		if seq <= s.in || !hmac.Equal(b[n:], tag(s.key, b[:n])) {
			return nil
		}
		if s.addr == nil {
			if now.Sub(s.last) > 30*time.Second || b[12] != 1 {
				return nil
			}
			s.addr = p.addr
			h.recordRoomUsage(r, 1, consumption{})
			if err := h.dispatch(r, 1, i, le.AppendUint64(nil, uint64(s.player))); err != nil {
				return err
			}
		}
		h.recordRoomUsage(r, 0, consumption{in: int64(len(b))})
		s.last, s.in, s.addr = now, seq, p.addr
		switch b[12] {
		case 1:
			presence := le.AppendUint32(nil, r.mask())
			if r.config != nil {
				presence = append(presence, 0)
				if r.sealed {
					presence[4] = 1
				}
			}
			h.send(r, s, 1, byte(i), presence)
		case 2:
			if n > 15 && (r.config == nil || r.sealed) {
				return h.dispatch(r, 2, i, b[15:n])
			}
		case 3:
			return h.drop(r, i)
		}
		return nil
	}
	return nil
}

func (h *hub) drop(r *match, i int) error {
	s := r.players[i]
	r.players[i] = nil
	h.mu.Lock()
	delete(h.routes, s.id)
	h.mu.Unlock()
	if s.addr != nil {
		h.recordRoomUsage(r, -1, consumption{})
		if err := h.dispatch(r, 4, i, nil); err != nil {
			return err
		}
	}
	return nil
}

func (h *hub) tick(r *match, now time.Time) error {
	for i, s := range r.players {
		if s == nil {
			continue
		}
		if !h.roomSeatActive(r, s, now) {
			if err := h.drop(r, i); err != nil {
				return err
			}
			continue
		}
		s.received = 0
		if r.config != nil && s.addr != nil && now.Sub(s.last) > idleLimit {
			// Keep the seat for a fresh HTTPS ticket, without counting disconnected time.
			if err := h.drop(r, i); err != nil {
				return err
			}
			r.players[i] = &seat{player: s.player, hash: s.hash, last: now, privateMatch: s.privateMatch}
			continue
		}
		if (s.addr == nil && now.Sub(s.last) > 30*time.Second) || (s.addr != nil && now.Sub(s.last) > idleLimit) {
			if err := h.drop(r, i); err != nil {
				return err
			}
		}
	}
	if r.queued && !r.sealed {
		if bits.OnesCount32(r.mask()) == r.config.capacity {
			r.sealed = true
		} else if now.After(r.readyBy) {
			return asleep
		}
	}
	if r.instance != nil {
		if r.players != [maxPlayers]*seat{} {
			r.instance.lastOccupied = now
		}
		if !r.instance.persistent && now.Sub(r.instance.lastOccupied) >= r.instance.idleAfter {
			return errInstanceSleep
		}
		// Always-on modules keep ticking, even when there are no players.
		return h.dispatch(r, 3, 0, nil)
	}
	if r.players == [maxPlayers]*seat{} {
		return asleep
	}
	if r.mask() != 0 && (r.config == nil || r.sealed) {
		return h.dispatch(r, 3, 0, nil)
	}
	return nil
}

// A logout or expired identity session stops a connected seat.
func (h *hub) refresh(r *match) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for i, s := range r.players {
		if s == nil {
			continue
		}
		var valid bool
		if s.privateMatch || r.serviceBuild.Environment != "" {
			valid = h.roomSeatActive(r, s, time.Now())
		} else if err := h.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM sessions WHERE digest=$1 AND account_id=$2 AND expires>now())", s.hash, s.player).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			if err := h.drop(r, i); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *hub) shutdown() {
	h.creation.Lock()
	close(h.stop)
	h.socket.Close()
	h.creation.Unlock()
	h.active.Wait()
	if h.db != nil {
		if e := h.runtimeUsage.flush(h.db); e != nil {
			log.Print("Runtime usage shutdown checkpoint failed")
		}
		if err := h.usage.flush(h.db); err != nil {
			log.Print("usage shutdown checkpoint failed")
		}
	}
}

func (h *hub) run(r *match) {
	defer h.active.Done()
	ticks := time.NewTicker(tickPeriod)
	defer ticks.Stop()
	refresh := time.NewTicker(5 * time.Second)
	defer refresh.Stop()
	var control <-chan struct{}
	if r.instance != nil {
		control = r.instance.stop
	}
	for {
		var err error
		select {
		case <-control:
			r.mu.Lock()
			err = errInstanceStopped
		case <-h.stop:
			r.mu.Lock()
			err = asleep
		case p := <-r.queue:
			r.mu.Lock()
			r.entered = p.entered
			err = h.handle(r, p, time.Now())
		case now := <-ticks.C:
			r.mu.Lock()
			err = h.tick(r, now)
		case <-refresh.C:
			r.mu.Lock()
			err = h.refresh(r)
		}
		if err != nil {
			r.closed = true
			if r.machine != nil && (r.machine.module.IsClosed() || err == invalidModule || errors.Is(err, errRuntimeBudget) || errors.Is(err, errRuntimeDeadline)) {
				kind := "match"
				if r.instance != nil {
					kind = "instance"
				}
				if r.serviceBuild.Environment == "" {
					reportFailure(r.room.Game, r.room.Version, kind, err)
				}
				log.Printf("game %s stopped: %v", r.room.Game, err)
			}
			if r.machine != nil {
				if !r.machine.module.IsClosed() {
					h.dispatch(r, 5, 0, nil)
				}
				r.machine.close()
			}
			for i, s := range r.players {
				if s != nil && s.addr != nil {
					h.send(r, s, 3, byte(i), nil)
					h.recordRoomUsage(r, -1, consumption{})
				}
			}
			r.mu.Unlock()
			h.instanceExit(r, err)
			h.mu.Lock()
			for id, room := range h.routes {
				if room == r {
					delete(h.routes, id)
				}
			}
			delete(h.rooms, r.room.Code)
			h.mu.Unlock()
			if r.instance != nil {
				close(r.instance.done)
			}

			return
		}
		r.mu.Unlock()
	}
}

// A signed module may select one private server-written record for admission.
// Copy only the authenticated player's state into the isolated session VM.
func (h *hub) loadAdmission(r *match, player int64) error {
	v := r.machine
	f := v.module.ExportedFunction("arc_record")
	if f == nil {
		return nil
	}
	if r.serviceBuild.Environment != "" {
		// This retired, unscoped game_records lookup predates launch
		// realms. No new lane may read it; use scoped Cloud Data instead.
		return errDenied
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	res, cost, e := execute(ctx, f)
	v.spent += cost
	if v.measure != nil {
		v.measure(cost)
	}
	if e != nil || len(res) != 1 || res[0] < 1 || res[0] > 24 {
		return errConflict
	}
	b, ok := v.module.Memory().Read(v.ptr, uint32(res[0]))
	if !ok || !sessionName.Match(b) {
		return errConflict
	}
	var stored []byte
	err := h.db.QueryRowContext(ctx, "SELECT value FROM game_records WHERE game=$1 AND owner_id=$2 AND collection='rpc' AND key=$3", r.room.Game, player, string(b)).Scan(&stored)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	var packet [230]byte
	packet[0] = byte(len(stored))
	copy(packet[1:], stored)
	if !v.module.Memory().Write(v.ptr, packet[:]) {
		return invalidModule
	}
	h.recordRoomUsage(r, 0, consumption{reads: 1})
	return nil
}
