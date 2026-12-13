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

const maxPlayers = 4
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
	key      []byte
	hash     []byte
	id       uint64
	addr     *net.UDPAddr
	last     time.Time
	in, out  uint32
	received int
}
type match struct {
	room    lobbyView
	start   time.Time
	players [maxPlayers]*seat
	queue   chan packet
	machine *vm
	mu      sync.Mutex
	closed  bool
}
type hub struct {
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
	h := &hub{db: db, socket: conn, rooms: map[string]*match{}, routes: map[uint64]*match{}}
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
	room := reply.Lobby
	pos := -1
	for _, i := range reply.Items {
		if i.Nick == reply.Nick {
			pos = int(i.ID) - 1
		}
	}
	key, err := hex.DecodeString(reply.Ticket)
	if err != nil || len(key) != 32 || pos < 0 || pos >= 4 {
		return errConflict
	}
	fingerprint := sha512.Sum512(key)
	id := le.Uint64(fingerprint[:8])
	// Do not block packet routing during database access or instantiation.
	h.creation.Lock()
	defer h.creation.Unlock()
	h.mu.RLock()
	r := h.rooms[room.Code]
	full := len(h.rooms) >= maxRooms
	h.mu.RUnlock()
	if r == nil {
		if full {
			return errConflict
		}
		r = &match{room: *room, start: time.Now(), queue: make(chan packet, 96)}
		if mode == "wasm" {
			var code []byte
			if err = h.db.QueryRow("SELECT wasm FROM match_modules WHERE game=$1 AND version=$2", room.Game, room.Version).Scan(&code); err != nil {
				return err
			}
			if r.machine, err = newVM(code); err != nil {
				return err
			}
		}
		h.mu.Lock()
		h.rooms[room.Code] = r
		h.mu.Unlock()
		go h.run(r)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || (r.machine != nil) != (mode == "wasm") || r.room.Game != room.Game || r.room.Version != room.Version {
		return errConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if old := r.players[pos]; old != nil {
		delete(h.routes, old.id)
	}
	r.players[pos] = &seat{id: id, key: key, hash: digest(reply.Ticket), last: time.Now()}
	h.routes[id] = r
	return nil
}

func tag(key, b []byte) []byte {
	mac := hmac.New(sha512.New, key)
	mac.Write(b)
	return mac.Sum(nil)[:16]
}

func (r *match) mask() byte {
	var mask byte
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
	buf[12], buf[13], buf[14] = kind|128, src, r.mask()
	n := 15 + copy(buf[15:], payload)
	copy(buf[n:], tag(s.key, buf[:n]))
	h.socket.WriteToUDP(buf[:n+16], s.addr)
}

func (h *hub) dispatch(r *match, kind, src int, data []byte) error {
	if r.machine != nil {
		var err error
		data, err = r.machine.call(kind, src, data)
		if err != nil {
			return err
		}
		src = 255
	}
	if len(data) > 0 {
		for i, s := range r.players {
			if i != src && s != nil && s.addr != nil {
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
		if s == nil || s.id != id {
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
			if err := h.dispatch(r, 1, i, nil); err != nil {
				return err
			}
		}
		s.last, s.in, s.addr = now, seq, p.addr
		switch b[12] {
		case 1:
			h.send(r, s, 1, byte(i), nil)
		case 2:
			if n > 15 {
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
		if err := h.dispatch(r, 4, i, nil); err != nil {
			return err
		}
	}
	if i == 0 {
		return errors.New("host left")
	}
	return nil
}

func (h *hub) tick(r *match, now time.Time) error {
	if now.Sub(r.start) > matchLimit {
		return errors.New("match limit")
	}
	for i, s := range r.players {
		if s == nil {
			continue
		}
		s.received = 0
		if (s.addr == nil && now.Sub(s.last) > 30*time.Second) || (s.addr != nil && now.Sub(s.last) > idleLimit) {
			if err := h.drop(r, i); err != nil {
				return err
			}
		}
	}
	if now.Sub(r.start) > 30*time.Second && r.mask()&1 == 0 {
		return errors.New("host absent")
	}
	if r.mask() != 0 {
		return h.dispatch(r, 3, 0, nil)
	}
	return nil
}

// Refresh only seats which proved possession of a ticket. A logout, ticket
// rotation or closed lobby stops forwarding even if packets are still flowing.
func (h *hub) refresh(r *match) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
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

func (h *hub) run(r *match) {
	ticks := time.NewTicker(tickPeriod)
	defer ticks.Stop()
	refresh := time.NewTicker(5 * time.Second)
	defer refresh.Stop()
	for {
		var err error
		select {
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
			if r.machine != nil {
				if !r.machine.module.IsClosed() {
					h.dispatch(r, 5, 0, nil)
				}
				r.machine.close()
			}
			for i, s := range r.players {
				if s != nil && s.addr != nil {
					h.send(r, s, 3, byte(i), nil)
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
			if _, e := h.db.Exec("DELETE FROM lobbies WHERE code=$1 AND started IS NOT NULL", r.room.Code); e != nil {
				log.Print("match cleanup failed")
			}
			return
		}
		r.mu.Unlock()
	}
}
