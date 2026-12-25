package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"errors"
	"log"
	"math/bits"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const maxPlayers = 32
const maxRooms = 64 // on one node
const packetLimit = 230
const idleLimit = 15 * time.Second
const tickPeriod = 100 * time.Millisecond

var asleep = errors.New("empty session")

type packet struct {
	entered time.Time
	addr    *net.UDPAddr
	data    []byte
}

// slot is a player's place in a room. Without a key it is only a reservation.
type slot struct {
	admission, player int64
	key               []byte
	id                uint64
	addr              *net.UDPAddr
	last              time.Time
	in, out           uint32
	received          int
}
type room struct {
	code                  string
	spec                  roomSpec
	profileIn, profileOut int64
	entered               time.Time
	opened, readyBy       time.Time
	lastOccupied          time.Time // of an instance
	occupied              bool      // somebody has been here
	sealed, closed        bool
	players               [maxPlayers]*slot
	queue                 chan packet
	stop                  chan error
	machine               *vm
	cloud                 *roomCloud // owned by the run loop
	mu                    sync.Mutex
	use                   consumption
	reported              time.Time
	sent                  sentState
}

// sentState is what the main server already knows about a room.
type sentState struct {
	seats           [maxPlayers]seatState
	sealed, closing bool
}

// engine is one match node. It has no database: what needs one is asked of the
// main server over the link.
type engine struct {
	socket   *net.UDPConn
	stop     chan struct{}
	active   sync.WaitGroup
	sampling atomic.Bool
	probe    atomic.Pointer[string]
	mu       sync.RWMutex
	rooms    map[string]*room
	routes   map[uint64]*room
	linkMu   sync.RWMutex
	link     nodeLink
}

func startEngine(port int) (*engine, error) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: port})
	if err != nil {
		return nil, err
	}
	e := &engine{socket: conn, stop: make(chan struct{}), rooms: map[string]*room{}, routes: map[uint64]*room{}}
	go e.listen()
	go e.report()
	return e, nil
}

func (e *engine) listen() {
	var buf [512]byte
	for {
		n, addr, err := e.socket.ReadFromUDP(buf[:])
		if err != nil {
			return
		}
		if n < 31 || n > 31+packetLimit {
			continue
		}
		e.mu.RLock()
		r := e.routes[le.Uint64(buf[:8])]
		e.mu.RUnlock()
		if r == nil {
			if probe := e.probe.Load(); probe != nil && string(buf[:n]) == *probe && e.probe.CompareAndSwap(probe, nil) {
				e.emit(frame{Kind: "probed", Data: []byte(*probe)})
			}
			continue
		}
		var entered time.Time
		if e.sampled(r) {
			entered = time.Now()
		}
		select {
		case r.queue <- packet{entered, addr, append([]byte(nil), buf[:n]...)}:
		default:
		}
	}
}

func (e *engine) report() {
	var meter machineMeter
	ticks := time.NewTicker(2 * time.Second)
	defer ticks.Stop()
	for {
		load := meter.read()
		e.mu.RLock()
		load.Rooms = len(e.rooms)
		e.mu.RUnlock()
		for _, r := range e.all() {
			r.mu.Lock()
			load.Players += bits.OnesCount32(r.mask())
			r.mu.Unlock()
		}
		e.emit(frame{Kind: "load", Load: &load})
		select {
		case <-ticks.C:
		case <-e.stop:
			return
		}
	}
}

func (e *engine) all() []*room {
	e.mu.RLock()
	defer e.mu.RUnlock()
	rooms := make([]*room, 0, len(e.rooms))
	for _, r := range e.rooms {
		rooms = append(rooms, r)
	}
	return rooms
}

func (e *engine) emit(f frame) bool {
	e.linkMu.RLock()
	l := e.link
	e.linkMu.RUnlock()
	return l != nil && l.offer(f)
}

// attach tells the main server about every room again, then follows its orders
// until the link breaks.
func (e *engine) attach(l nodeLink) {
	e.linkMu.Lock()
	e.link = l
	e.linkMu.Unlock()
	for _, r := range e.all() {
		r.mu.Lock()
		e.publish(r, true)
		r.mu.Unlock()
	}
	e.mu.RLock()
	codes := make([]string, 0, len(e.rooms))
	for code := range e.rooms {
		codes = append(codes, code)
	}
	l.offer(frame{Kind: "snapshot", Rooms: codes}) // a room that closes from now on says so afterwards
	e.mu.RUnlock()
	for {
		f, ok := l.next()
		if !ok {
			break
		}
		e.order(f)
	}
	e.linkMu.Lock()
	if e.link == l {
		e.link = nil
	}
	e.linkMu.Unlock()
	for _, r := range e.all() { // an answer on its way is lost; the module may ask again
		r.cloud.deliver(0, cloudReply{status: 503})
	}
}

func (e *engine) order(f frame) {
	var err error
	switch f.Kind {
	case "open":
		if err = errConflict; f.Spec != nil {
			err = e.open(f.Room, *f.Spec)
		}
	case "sampling":
		e.sampling.Store(f.On)
	case "probe":
		probe := string(f.Data)
		e.probe.Store(&probe)
	case "admit", "drop", "start", "stop", "transfer", "answer":
		e.mu.RLock()
		r := e.rooms[f.Room]
		e.mu.RUnlock()
		if r == nil {
			err = errConflict
			break
		}
		switch f.Kind {
		case "stop":
			select {
			case r.stop <- nodeError(f.Error):
			default:
			}
		case "answer":
			r.cloud.deliver(f.ID, cloudReply{payload: f.Data, status: f.Status, err: nodeError(f.Error)})
			return // not a request
		default:
			err = e.change(r, f)
		}
	}
	if f.ID != 0 {
		e.emit(frame{Kind: "reply", ID: f.ID, Error: nodeErrorName(err)})
	}
}

func (e *engine) change(r *room, f frame) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errConflict
	}
	defer e.publish(r, false)
	switch f.Kind {
	case "admit":
		return e.admit(r, f)
	case "start":
		r.sealed = true
	case "drop":
		for i, s := range r.players {
			if s != nil && s.admission == f.Admission {
				return e.drop(r, i)
			}
		}
	case "transfer":
		// The running source game explicitly allows this exact target. No
		// mutating work belongs in this hook: it can run again after an error.
		vm := r.machine
		if vm == nil || vm.module.ExportedFunction("arc_transfer") == nil || !vm.module.Memory().Write(vm.ptr, f.Data) ||
			vm.hook("arc_transfer", uint64(f.Player), uint64(len(f.Data))) != nil {
			return errInstanceDenied
		}
	}
	return nil
}

func (e *engine) open(code string, spec roomSpec) error {
	select {
	case <-e.stop:
		return errInstanceUnavailable
	default:
	}
	if code == "" || spec.Seats < 1 || spec.Seats > maxPlayers || len(spec.Roster) > spec.Seats {
		return errConflict
	}
	e.mu.RLock()
	full, taken := len(e.rooms) >= maxRooms, e.rooms[code] != nil
	e.mu.RUnlock()
	if full {
		return errQueueUnavailable
	}
	if taken {
		return errConflict
	}
	now := time.Now()
	module := spec.Module
	spec.Module = nil
	r := &room{code: code, spec: spec, opened: now, readyBy: now.Add(25 * time.Second), lastOccupied: now, sealed: spec.Instance != nil,
		queue: make(chan packet, 96), stop: make(chan error, 1)}
	if len(module) > 0 {
		vm, err := newVM(module)
		if err != nil {
			return err
		}
		r.machine = vm
		vm.persistent = true
		vm.measure = func(cost time.Duration) { r.use.calls++; r.use.cpu += int64(cost) }
		if err = r.begin(); err != nil {
			vm.close()
			return err
		}
	}
	for i, p := range spec.Roster {
		r.players[i] = &slot{admission: p.Admission, player: p.Player, last: now}
	}
	r.mu.Lock()
	e.mu.Lock()
	e.rooms[code] = r
	e.mu.Unlock()
	e.sample(r, "start", 0, false)
	e.publish(r, true)
	r.mu.Unlock()
	e.active.Add(1)
	go e.run(r)
	return nil
}

func (r *room) begin() error {
	vm := r.machine
	if i := r.spec.Instance; i != nil {
		// The key is passed only to an explicitly exported hook; it is not
		// a disk path, SQL fragment, deployment location, or part of save policy.
		if !vm.module.Memory().Write(vm.ptr, []byte(i.Key)) {
			return invalidModule
		}
		if err := vm.hook("arc_instance", uint64(len(i.Key))); err != nil {
			return err
		}
	}
	if err := vm.hook("arc_init", uint64(r.spec.Seats)); err != nil {
		return err
	}
	for i, p := range r.spec.Roster {
		if err := vm.hook("arc_accept", uint64(p.Player), uint64(i)); err != nil {
			return err
		}
	}
	if !r.spec.Cloud || !vm.hasRPC() {
		return nil
	}
	m, err := vm.mailbox(context.Background())
	if err != nil {
		log.Printf("room without cloud data: %v", err)
		return nil
	}
	r.cloud = &roomCloud{mailbox: m, replies: make(chan cloudReply, 1)}
	return nil
}

// admit gives a player a key. A player who already has a place keeps it: the
// new key replaces the old connection.
func (e *engine) admit(r *room, f frame) error {
	if len(f.Data) != 32 {
		return errConflict
	}
	place := -1
	for i, s := range r.players[:r.spec.Seats] {
		if s == nil && place < 0 {
			place = i
		}
		if s != nil && s.player == f.Player {
			place = i
			break
		}
	}
	if place < 0 {
		return errConflict
	}
	if old := r.players[place]; old == nil {
		if r.machine != nil {
			if err := r.machine.hook("arc_accept", uint64(f.Player), uint64(place)); err != nil {
				return err
			}
		}
	} else {
		if old.addr != nil {
			e.send(r, old, 3, byte(place), nil)
		}
		if err := e.drop(r, place); err != nil {
			return err
		}
	}
	fingerprint := sha512.Sum512(f.Data)
	s := &slot{admission: f.Admission, player: f.Player, key: f.Data, id: le.Uint64(fingerprint[:8]), last: time.Now()}
	r.players[place], r.occupied = s, true
	e.mu.Lock()
	e.routes[s.id] = r
	e.mu.Unlock()
	return nil
}

// publish sends the seats when they differ from what the main server knows.
// The caller holds the room.
func (e *engine) publish(r *room, force bool) {
	now := sentState{sealed: r.sealed, closing: r.closed}
	for i, s := range r.players {
		if s != nil {
			now.seats[i] = seatState{Position: i, Admission: s.admission, Keyed: s.key != nil, Connected: s.addr != nil}
		}
	}
	if !force && now == r.sent {
		return
	}
	state := &roomState{Sealed: now.sealed, Closing: now.closing, Seats: []seatState{}}
	for _, s := range now.seats {
		if s.Admission != 0 {
			state.Seats = append(state.Seats, s)
		}
	}
	if e.emit(frame{Kind: "state", Room: r.code, State: state}) {
		r.sent = now
	}
}

// account reports what the room used. Without a link it is kept for later.
func (e *engine) account(r *room, now time.Time) {
	r.reported = now
	use := roomUse{r.use.in, r.use.out, r.use.calls, r.use.cpu, r.use.reads, r.use.writes, 0}
	if r.machine != nil {
		use.Spent = r.machine.spent.Milliseconds()
	}
	if r.use != (consumption{}) && e.emit(frame{Kind: "use", Room: r.code, Use: &use}) {
		r.use = consumption{}
	}
}

func tag(key, b []byte) []byte {
	mac := hmac.New(sha512.New, key)
	mac.Write(b)
	return mac.Sum(nil)[:16]
}

func (r *room) mask() uint32 {
	var mask uint32
	for i, s := range r.players {
		if s != nil && s.addr != nil {
			mask |= 1 << i
		}
	}
	return mask
}

func (e *engine) send(r *room, s *slot, kind, src byte, payload []byte) {
	var buf [261]byte
	le.PutUint64(buf[:8], s.id)
	s.out++
	le.PutUint32(buf[8:], s.out)
	buf[12], buf[13], buf[14] = kind|128, src, byte(r.mask())
	n := 15 + copy(buf[15:], payload)
	copy(buf[n:], tag(s.key, buf[:n]))
	if sent, err := e.socket.WriteToUDP(buf[:n+16], s.addr); err == nil {
		r.use.out += int64(sent)
		r.profileOut += int64(sent)
	}
}

func (e *engine) dispatch(r *room, kind, src int, data []byte) error {
	target := -1
	if r.machine != nil {
		var err error
		measure := e.sampled(r)
		var start time.Time
		if measure {
			start = time.Now()
		}
		data, err = r.machine.call(kind, src, data)
		if measure {
			e.sample(r, [...]string{"", "join", "packet", "tick", "leave", "stop"}[kind], time.Since(start), err != nil && err != asleep)
		}
		if err != nil {
			return err
		}
		target = r.machine.target
		src = 255
	}
	if len(data) > 0 {
		for i, s := range r.players {
			if (target < 0 || i == target) && i != src && s != nil && s.addr != nil {
				e.send(r, s, 2, byte(src), data)
			}
		}
	}
	return nil
}

func (e *engine) handle(r *room, p packet, now time.Time) error {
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
			if err := e.dispatch(r, 1, i, le.AppendUint64(nil, uint64(s.player))); err != nil {
				return err
			}
		}
		r.use.in += int64(len(b))
		r.profileIn += int64(len(b))
		s.last, s.in, s.addr = now, seq, p.addr
		switch b[12] {
		case 1:
			presence := append(le.AppendUint32(nil, r.mask()), 0)
			if r.sealed {
				presence[4] = 1
			}
			e.send(r, s, 1, byte(i), presence)
		case 2:
			if n > 15 && r.sealed {
				return e.dispatch(r, 2, i, b[15:n])
			}
		case 3:
			return e.drop(r, i)
		}
		return nil
	}
	return nil
}

func (e *engine) drop(r *room, i int) error {
	s := r.players[i]
	r.players[i] = nil
	if s.key != nil {
		e.mu.Lock()
		delete(e.routes, s.id)
		e.mu.Unlock()
	}
	if s.addr != nil {
		return e.dispatch(r, 4, i, nil)
	}
	return nil
}

func (e *engine) tick(r *room, now time.Time) error {
	if now.Sub(r.reported) >= time.Second {
		e.account(r, now)
	}
	for i, s := range r.players {
		if s == nil {
			continue
		}
		s.received = 0
		if s.addr != nil && now.Sub(s.last) > idleLimit {
			// Keep the seat for a fresh HTTPS ticket, without counting disconnected time.
			if err := e.drop(r, i); err != nil {
				return err
			}
			r.players[i] = &slot{admission: s.admission, player: s.player, last: now}
		} else if s.addr == nil && now.Sub(s.last) > 30*time.Second {
			if err := e.drop(r, i); err != nil {
				return err
			}
		}
	}
	if r.spec.Queued && !r.sealed {
		if bits.OnesCount32(r.mask()) == r.spec.Seats {
			r.sealed = true
		} else if now.After(r.readyBy) {
			return asleep
		}
	}
	empty := r.players == [maxPlayers]*slot{}
	if i := r.spec.Instance; i != nil {
		if !empty {
			r.lastOccupied = now
		}
		if !i.Persistent && now.Sub(r.lastOccupied) >= i.IdleAfter {
			return errInstanceSleep
		}
		// Always-on modules keep ticking, even when there are no players.
		return e.dispatch(r, 3, 0, nil)
	}
	if empty {
		if !r.occupied && now.Sub(r.opened) < 2*nodeCallLimit {
			return nil // the creator's admission is still on its way
		}
		return asleep
	}
	if r.mask() != 0 && r.sealed {
		return e.dispatch(r, 3, 0, nil)
	}
	return nil
}

func (e *engine) run(r *room) {
	defer e.active.Done()
	ticks := time.NewTicker(tickPeriod)
	defer ticks.Stop()
	for {
		var err error
		select {
		case reply := <-r.cloud.replied():
			r.mu.Lock()
			err = e.cloudReply(r, reply)
		case cause := <-r.stop:
			r.mu.Lock()
			if err = cause; err == nil {
				err = asleep
			}
		case <-e.stop:
			r.mu.Lock()
			err = asleep
		case p := <-r.queue:
			r.mu.Lock()
			r.entered = p.entered
			err = e.handle(r, p, time.Now())
		case now := <-ticks.C:
			r.mu.Lock()
			err = e.tick(r, now)
		}
		if err == nil {
			err = e.cloudPoll(r)
		}
		if err == nil {
			e.publish(r, false)
			r.mu.Unlock()
			continue
		}
		r.closed = true
		failed := r.machine != nil && (r.machine.module.IsClosed() || err == invalidModule || errors.Is(err, errRuntimeBudget) || errors.Is(err, errRuntimeDeadline))
		if r.machine != nil && !r.machine.module.IsClosed() {
			e.dispatch(r, 5, 0, nil)
		}
		for i, s := range r.players {
			if s != nil && s.addr != nil {
				e.send(r, s, 3, byte(i), nil)
			}
		}
		e.publish(r, false)
		r.mu.Unlock()
		// A closed match accepts nobody, and its instance cannot start again
		// before the last save is done.
		e.cloudDrain(r)
		r.mu.Lock()
		if r.machine != nil {
			r.machine.close()
		}
		e.account(r, time.Now())
		r.mu.Unlock()
		e.mu.Lock()
		for id, other := range e.routes {
			if other == r {
				delete(e.routes, id)
			}
		}
		delete(e.rooms, r.code)
		e.mu.Unlock()
		e.emit(frame{Kind: "closed", Room: r.code, Error: nodeErrorName(err), Failed: failed})
		return
	}
}

// endAll stops every room, for example when their main server is gone.
func (e *engine) endAll() {
	for _, r := range e.all() {
		select {
		case r.stop <- asleep:
		default:
		}
	}
}

func (e *engine) shutdown() {
	close(e.stop)
	e.active.Wait()
	e.socket.Close()
}

func (e *engine) sampled(r *room) bool {
	return r.spec.Instance != nil && r.spec.Profiled && e.sampling.Load()
}
func (e *engine) sample(r *room, action string, elapsed time.Duration, failed bool) {
	if !e.sampled(r) {
		return
	}
	i := r.spec.Instance
	pt := runtimePoint{Action: action, Instance: i.ID, Generation: i.Generation, Memory: -1, CPU: -1, Queue: -1, Exec: elapsed.Microseconds(), Players: bits.OnesCount32(r.mask()), Failed: failed, In: r.profileIn, Out: r.profileOut}
	r.profileIn, r.profileOut = 0, 0
	if action == "packet" && !r.entered.IsZero() {
		pt.Queue = max(0, (time.Since(r.entered) - elapsed).Microseconds())
	}
	if vm := r.machine; vm != nil {
		if !vm.module.IsClosed() {
			pt.Memory = int64(vm.module.Memory().Size())
		}
		if elapsed > 0 && vm.lastCPU >= 0 {
			pt.CPU = vm.lastCPU.Microseconds()
		}
	}
	e.emit(frame{Kind: "point", Room: r.code, Point: &pt})
}
