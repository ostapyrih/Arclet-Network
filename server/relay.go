package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"errors"
	"log"
	"net"
	"sync"
	"time"
)

const maxPlayers = 32
const maxRooms = 64
const packetLimit = 230
const idleLimit = 15 * time.Second
const matchLimit = 30 * time.Minute
const tickPeriod = 100 * time.Millisecond

type packet struct {
	addr *net.UDPAddr
	data []byte
}
type seat struct {
	player   int64
	key      []byte
	hash     []byte
	id       uint64
	addr     *net.UDPAddr
	last     time.Time
	in, out  uint32
	received int
}
type match struct {
	config  *sessionConfig
	sealed  bool
	world   int64
	saved   []byte
	room    lobbyView
	start   time.Time
	players [maxPlayers]*seat
	queue   chan packet
	machine *vm
	mu      sync.Mutex
	closed  bool
}
type hub struct {
	usage    meter
	stop     chan struct{}
	active   sync.WaitGroup
	creation sync.Mutex
	mu       sync.RWMutex
	db       *sql.DB
	socket   *net.UDPConn
	rooms    map[string]*match
	routes   map[uint64]*match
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
			select {
			case r.queue <- packet{addr, append([]byte(nil), buf[:n]...)}:
			default:
			}
		}
	}
}

func (h *hub) reserve(reply *result, mode string) error {
	// Do not block packet routing during database access or instantiation.
	h.creation.Lock()
	defer h.creation.Unlock()
	return h.reserveLocked(reply, mode, true)
}
func (h *hub) reserveLocked(reply *result, mode string, create bool) error {
	room := reply.Lobby
	pos := -1
	for _, i := range reply.Items {
		if i.Nick == reply.Nick {
			pos = int(i.ID) - 1
		}
	}
	key, err := hex.DecodeString(reply.Ticket)
	if err != nil || len(key) != 32 || (reply.world == 0 && reply.config == nil && (pos < 0 || pos >= 4)) {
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
	if r == nil {
		if full || !create {
			return errConflict
		}
		r = &match{config: reply.config, world: reply.world, room: *room, start: time.Now(), queue: make(chan packet, 96)}
		if mode == "wasm" {
			var code []byte
			if err = h.db.QueryRow("SELECT wasm FROM match_modules WHERE game=$1 AND version=$2", room.Game, room.Version).Scan(&code); err != nil {
				return err
			}
			if r.machine, err = newVM(code); err != nil {
				return err
			}
		}
		if r.machine != nil {
			r.machine.measure = func(cost time.Duration) { h.usage.record(r.room.Game, 0, consumption{calls: 1, cpu: int64(cost)}) }
		}
		if r.world != 0 || r.config != nil && r.config.save != "" {
			if err = h.restore(r); err != nil {
				r.machine.close()
				return err
			}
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
	if r.closed || r.config != reply.config || (r.machine != nil) != (mode == "wasm") || r.room.Game != room.Game || r.room.Version != room.Version {
		return errConflict
	}
	if r.flexible() {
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
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if old := r.players[pos]; old != nil {
		if old.addr != nil {
			h.usage.record(r.room.Game, -1, consumption{})
		}
		delete(h.routes, old.id)
	}
	r.players[pos] = &seat{id: id, key: key, hash: digest(reply.Ticket), last: time.Now()}
	if r.flexible() {
		r.players[pos].player = reply.player
		r.players[pos].hash = reply.session
	}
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
		h.usage.record(r.room.Game, 0, consumption{out: int64(sent)})
	}
}

func (h *hub) dispatch(r *match, kind, src int, data []byte) error {
	target := -1
	if r.machine != nil {
		var err error
		data, err = r.machine.call(kind, src, data)
		if err != nil {
			return err
		}
		target = r.machine.target
		src = 255
	}
	if len(data) > 0 {
		for i, s := range r.players {
			if (target < 0 || i == target) && i != src && s != nil && s.addr != nil {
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
			h.usage.record(r.room.Game, 1, consumption{})
			var player []byte
			if r.flexible() {
				player = le.AppendUint64(nil, uint64(s.player))
			}
			if err := h.dispatch(r, 1, i, player); err != nil {
				return err
			}
		}
		h.usage.record(r.room.Game, 0, consumption{in: int64(len(b))})
		s.last, s.in, s.addr = now, seq, p.addr
		switch b[12] {
		case 1:
			var presence []byte
			if r.flexible() {
				presence = le.AppendUint32(nil, r.mask())
				if r.config != nil {
					presence = append(presence, 0)
					if r.sealed {
						presence[4] = 1
					}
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
		h.usage.record(r.room.Game, -1, consumption{})
		if err := h.dispatch(r, 4, i, nil); err != nil {
			return err
		}
	}
	if i == 0 && !r.flexible() {
		return errors.New("host left")
	}
	return nil
}

func (h *hub) tick(r *match, now time.Time) error {
	if !r.flexible() && now.Sub(r.start) > matchLimit {
		return errors.New("match limit")
	}
	for i, s := range r.players {
		if s == nil {
			continue
		}
		s.received = 0
		if r.config != nil && s.addr != nil && now.Sub(s.last) > idleLimit {
			// Keep the seat for a fresh HTTPS ticket, without counting disconnected time.
			if err := h.drop(r, i); err != nil {
				return err
			}
			r.players[i] = &seat{player: s.player, hash: s.hash, last: now}
			continue
		}
		if (s.addr == nil && now.Sub(s.last) > 30*time.Second) || (s.addr != nil && now.Sub(s.last) > idleLimit) {
			if err := h.drop(r, i); err != nil {
				return err
			}
		}
	}
	if r.flexible() {
		if r.players == [maxPlayers]*seat{} {
			return asleep
		}
	} else if now.Sub(r.start) > 30*time.Second && r.mask()&1 == 0 {
		return errors.New("host absent")
	}
	if r.mask() != 0 && (r.config == nil || r.sealed) {
		return h.dispatch(r, 3, 0, nil)
	}
	return nil
}

// Refresh only seats which proved possession of a ticket. A logout, ticket
// rotation or closed lobby stops forwarding even if packets are still flowing.
func (h *hub) refresh(r *match) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if r.flexible() {
		return h.refreshWorld(ctx, r)
	}
	for i, s := range r.players {
		if s == nil || s.addr == nil {
			continue
		}
		res, err := h.db.ExecContext(ctx, `UPDATE lobby_members m SET expires=now()+interval '90 seconds'
 FROM sessions s WHERE room=$1 AND seat=$2 AND ticket_digest=$3 AND s.digest=m.session_digest
 AND s.expires>now() AND m.expires>now()`, r.room.Code, i, s.hash)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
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
	for {
		var err error
		select {
		case <-h.stop:
			r.mu.Lock()
			err = asleep
		case p := <-r.queue:
			r.mu.Lock()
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
			if r.machine != nil && (r.machine.module.IsClosed() || err == invalidModule) {
				reportFailure(r.room.Game, r.room.Version, "match")
				log.Printf("game %s stopped: %v", r.room.Game, err)
			}
			if r.machine != nil {
				if !r.machine.module.IsClosed() {
					h.dispatch(r, 5, 0, nil)
				}
				if (r.world != 0 || r.config != nil && r.config.save != "") && err == asleep && !r.machine.module.IsClosed() {
					if e := h.checkpoint(r); e != nil {
						log.Print("world checkpoint: ", e)
					}
				}
				r.machine.close()
			}
			for i, s := range r.players {
				if s != nil && s.addr != nil {
					h.send(r, s, 3, byte(i), nil)
					h.usage.record(r.room.Game, -1, consumption{})
				}
			}
			r.mu.Unlock()
			h.mu.Lock()
			for id, room := range h.routes {
				if room == r {
					delete(h.routes, id)
				}
			}
			delete(h.rooms, r.room.Code)
			h.mu.Unlock()
			if r.flexible() {
				return
			}
			if _, e := h.db.Exec("DELETE FROM lobbies WHERE code=$1 AND started IS NOT NULL", r.room.Code); e != nil {
				log.Print("match cleanup failed")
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
	h.usage.record(r.room.Game, 0, consumption{reads: 1})
	return nil
}
