package main

import (
	"context"
	"sync"
	"time"
)

// A match or Runtime instance uses the same mailbox as a call from the game, but
// never waits: the main server runs a request outside the match loop and its
// reply is one more event of that loop.
type roomCloud struct {
	mailbox *cloudMailbox
	replies chan cloudReply
	mu      sync.Mutex
	pending int64 // the request that is out, 0 for none
	last    int64
}

type cloudReply struct {
	payload []byte
	status  int
	err     error
}

const (
	matchCloudCPU   = 35 * time.Millisecond // the budget of one second
	matchCloudDrain = 3 * time.Second
)

func (c *roomCloud) replied() <-chan cloudReply {
	if c == nil {
		return nil
	}
	return c.replies
}

// deliver hands over the answer of request id, or of any request for 0. An
// answer nobody waits for is dropped.
func (c *roomCloud) deliver(id int64, reply cloudReply) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending != 0 && (id == 0 || id == c.pending) {
		c.replies <- reply // one request is out at a time, so there is room
		c.pending = 0
	}
}

// cloudPoll starts the module's next request, if it has one and none is running.
func (e *engine) cloudPoll(r *room) error {
	if r.cloud == nil || r.cloud.busy() || r.machine.module.IsClosed() {
		return nil
	}
	return e.cloudStep(r, nil, mailboxPoll)
}

// busy is true until the run loop has taken the answer.
func (c *roomCloud) busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pending != 0 || len(c.replies) != 0
}

func (e *engine) cloudReply(r *room, reply cloudReply) error {
	if reply.err != nil {
		return reply.err
	}
	return e.cloudStep(r, reply.payload, reply.status)
}

func (e *engine) cloudStep(r *room, payload []byte, status int) error {
	v, c := r.machine, r.cloud
	if now := time.Now(); now.Sub(v.window) >= time.Second {
		v.window, v.spent = now, 0
	}
	if v.spent >= matchCloudCPU && status == mailboxPoll {
		return nil // the next event asks again
	}
	request, answer, cost, err := c.mailbox.step(context.Background(), payload, status, matchCloudCPU)
	v.spent += cost
	v.measure(cost)
	if err != nil {
		return err
	}
	if answer != nil {
		return invalidModule // nobody called
	}
	if request == nil {
		return nil
	}
	if request[0] == 2 || request[0] == 3 {
		r.use.writes++
	} else {
		r.use.reads++
	}
	c.mu.Lock()
	c.last++
	id := c.last
	c.pending = id
	c.mu.Unlock()
	if !e.emit(frame{Kind: "cloud", Room: r.code, ID: id, Data: request, Size: c.mailbox.size}) {
		// Try again a little later, not in a busy loop.
		time.AfterFunc(time.Second, func() { c.deliver(id, cloudReply{status: 503}) })
	}
	return nil
}

// cloudDrain finishes what the module still wants to save, bounded in time.
func (e *engine) cloudDrain(r *room) {
	if r.cloud == nil {
		return
	}
	limit := time.NewTimer(matchCloudDrain)
	defer limit.Stop()
	live := !r.machine.module.IsClosed()
	if live {
		r.mu.Lock()
		r.machine.window = time.Time{} // the last save has a budget of its own
		live = e.cloudPoll(r) == nil
		r.mu.Unlock()
	}
	for r.cloud.busy() {
		select {
		case reply := <-r.cloud.replies:
			if !live {
				return
			}
			r.mu.Lock()
			live = e.cloudReply(r, reply) == nil
			r.mu.Unlock()
		case <-limit.C:
			return
		}
	}
}
