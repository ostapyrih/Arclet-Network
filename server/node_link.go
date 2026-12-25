package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// A match node holds UDP rooms and game modules. The main server holds the
// database, accounts and admissions. They talk over one ordered link of frames:
// the main server's own node through memory, any other through a WebSocket that
// the node opens itself.
//
// Raise nodeProtocol when a frame changes its meaning: a node of another
// protocol gets no matches until it is updated.
const nodeProtocol = 1

const (
	matchPort     = 8788             // consoles know no other for ordinary Sessions
	nodeGrace     = 15 * time.Second // how long matches outlive a broken link
	nodeSilence   = 15 * time.Second
	nodeCallLimit = 3 * time.Second
)

type frame struct {
	Kind      string        `json:"kind"`
	ID        int64         `json:"id,omitempty"` // of a request and its reply
	Room      string        `json:"room,omitempty"`
	Error     string        `json:"error,omitempty"`
	Failed    bool          `json:"failed,omitempty"` // the module stopped the room
	Admission int64         `json:"admission,omitempty"`
	Player    int64         `json:"player,omitempty"`
	Status    int           `json:"status,omitempty"`
	Size      int           `json:"size,omitempty"`
	On        bool          `json:"on,omitempty"`
	Data      []byte        `json:"data,omitempty"`
	Spec      *roomSpec     `json:"spec,omitempty"`
	State     *roomState    `json:"state,omitempty"`
	Use       *roomUse      `json:"use,omitempty"`
	Load      *nodeLoad     `json:"load,omitempty"`
	Hello     *nodeHello    `json:"hello,omitempty"`
	Rooms     []string      `json:"rooms,omitempty"`
	Point     *runtimePoint `json:"point,omitempty"`
}

// roomSpec is everything a node needs to know to run a room. It names no
// account data beyond the numbers that the game module sees.
type roomSpec struct {
	Seats    int          `json:"seats"`
	Module   []byte       `json:"module,omitempty"` // empty: the room only relays
	Queued   bool         `json:"queued,omitempty"` // starts by itself once everybody is here
	Roster   []rosterSeat `json:"roster,omitempty"`
	Instance *instanceRun `json:"instance,omitempty"`
	Cloud    bool         `json:"cloud,omitempty"`
	Profiled bool         `json:"profiled,omitempty"`
}
type rosterSeat struct {
	Admission int64 `json:"admission"`
	Player    int64 `json:"player"`
}
type instanceRun struct {
	ID         int64         `json:"id"`
	Generation int64         `json:"generation"`
	Key        string        `json:"key"`
	Persistent bool          `json:"persistent,omitempty"`
	IdleAfter  time.Duration `json:"idleAfter"`
}
type roomState struct {
	Seats   []seatState `json:"seats"`
	Sealed  bool        `json:"sealed,omitempty"`
	Closing bool        `json:"closing,omitempty"`
}
type seatState struct {
	Position  int   `json:"position"`
	Admission int64 `json:"admission"`
	Keyed     bool  `json:"keyed,omitempty"`
	Connected bool  `json:"connected,omitempty"`
}
type roomUse struct {
	In     int64 `json:"in"`
	Out    int64 `json:"out"`
	Calls  int64 `json:"calls"`
	CPU    int64 `json:"cpu"`
	Reads  int64 `json:"reads"`
	Writes int64 `json:"writes"`
	Spent  int64 `json:"spent"` // milliseconds of the module's current second
}
type nodeLoad struct {
	Rooms       int     `json:"rooms"`
	Players     int     `json:"players"`
	CPU         float64 `json:"cpu"` // share of the whole machine, 0 to 1
	Cores       int     `json:"cores"`
	Memory      int64   `json:"memory"`
	MemoryTotal int64   `json:"memoryTotal"`
}
type nodeHello struct {
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
	Boot     string `json:"boot"`          // this run of the node
	Hub      string `json:"hub,omitempty"` // the run of the main server its rooms belong to
}

var (
	errNodeLost      = errors.New("match node unavailable")
	errInstanceMoved = errors.New("instance moved")
)

// Errors cross the link as names. Anything else is a failure of the module.
var nodeErrors = map[string]error{
	"conflict": errConflict, "denied": errInstanceDenied, "unavailable": errInstanceUnavailable, "full": errQueueUnavailable,
	"module": invalidModule, "deadline": errRuntimeDeadline, "budget": errRuntimeBudget, "no-module": errRuntimeUnavailable,
	"asleep": asleep, "idle": errInstanceSleep, "stopped": errInstanceStopped, "moved": errInstanceMoved, "lost": errNodeLost,
}
var errModuleFailed = errors.New("module failed")

func nodeErrorName(err error) string {
	if err == nil {
		return ""
	}
	for name, known := range nodeErrors {
		if errors.Is(err, known) {
			return name
		}
	}
	return "failed"
}
func nodeError(name string) error {
	if name == "" {
		return nil
	}
	if err := nodeErrors[name]; err != nil {
		return err
	}
	return errModuleFailed
}

type nodeLink interface {
	offer(frame) bool    // false once the link is closed
	next() (frame, bool) // waits; false once the link is closed
	close()
}

type pipeLink struct {
	in, out chan frame
	done    chan struct{}
	once    *sync.Once
}

// nodePipe is the link of the node inside the main server.
func nodePipe() (nodeLink, nodeLink) {
	a, b, done, once := make(chan frame, 1024), make(chan frame, 1024), make(chan struct{}), &sync.Once{}
	return &pipeLink{a, b, done, once}, &pipeLink{b, a, done, once}
}
func (p *pipeLink) offer(f frame) bool {
	select {
	case <-p.done:
		return false
	default:
	}
	select {
	case p.out <- f:
		return true
	case <-p.done:
		return false
	}
}
func (p *pipeLink) next() (frame, bool) {
	select {
	case f := <-p.in:
		return f, true
	case <-p.done:
		return frame{}, false
	}
}
func (p *pipeLink) close() { p.once.Do(func() { close(p.done) }) }

// socketLink never makes a game wait for the network: a link that cannot keep
// up is closed, and the node connects again.
type socketLink struct {
	conn   *websocket.Conn
	out    chan frame
	ctx    context.Context
	cancel context.CancelFunc
}

func newSocketLink(conn *websocket.Conn, limit int64) *socketLink {
	conn.SetReadLimit(limit)
	ctx, cancel := context.WithCancel(context.Background())
	l := &socketLink{conn: conn, out: make(chan frame, 1024), ctx: ctx, cancel: cancel}
	go l.write()
	return l
}
func (l *socketLink) write() {
	defer l.conn.CloseNow()
	for {
		select {
		case <-l.ctx.Done():
			return
		case f := <-l.out:
			data, err := json.Marshal(f)
			if err == nil {
				ctx, cancel := context.WithTimeout(l.ctx, 10*time.Second)
				err = l.conn.Write(ctx, websocket.MessageText, data)
				cancel()
			}
			if err != nil {
				l.cancel()
				return
			}
		}
	}
}
func (l *socketLink) offer(f frame) bool {
	if l.ctx.Err() != nil {
		return false
	}
	select {
	case l.out <- f:
		return true
	default:
		l.cancel()
		return false
	}
}
func (l *socketLink) next() (f frame, ok bool) {
	ctx, cancel := context.WithTimeout(l.ctx, nodeSilence)
	defer cancel()
	_, data, err := l.conn.Read(ctx)
	if err != nil || json.Unmarshal(data, &f) != nil {
		l.cancel()
		return frame{}, false
	}
	return f, true
}
func (l *socketLink) close() { l.cancel() }
