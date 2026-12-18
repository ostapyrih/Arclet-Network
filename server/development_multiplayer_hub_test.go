package main

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestPrivateUDPLeaseCannotOutliveScopedGrant(t *testing.T) {
	now := time.Now().UTC()
	v, slot := 256, 0
	a := privateMultiplayerAdmission{actor: 2, deviceAlias: strings.Repeat("a", 64),
		scope: devBuildScope{Game: "garden", Version: &v, Hash: strings.Repeat("b", 128), LaunchID: 10, Slot: &slot},
		until: now.Add(4 * time.Second)}
	h := &hub{routes: make(map[uint64]*match)}
	key, err := h.privatePlay.grant(a, now)
	if err != nil {
		t.Fatal(err)
	}
	if !h.privatePlay.active(key, 2, "garden", v, a.scope.Hash, now.Add(3*time.Second)) ||
		h.privatePlay.active(key, 2, "garden", v, a.scope.Hash, now.Add(4*time.Second)) ||
		h.privatePlay.active(key, 2, "garden", v, strings.Repeat("c", 128), now) {
		t.Fatal("incorrect private lease scope or expiry")
	}
	next := a
	next.scope.LaunchID++
	next.until = now.Add(time.Hour)
	other, err := h.privatePlay.grant(next, now)
	if err != nil || bytes.Equal(other, key) {
		t.Fatal("different launch reused the same admission")
	}
	r := &match{room: lobbyView{Game: "garden", Version: v}, queued: true, privateMatch: true, config: &sessionConfig{capacity: 2}}
	r.players[0] = &seat{id: 37, hash: key, player: 2, privateMatch: true, last: now}
	h.routes[37] = r
	_ = h.tick(r, now.Add(4*time.Second))
	if r.players[0] != nil || h.routes[37] != nil {
		t.Fatal("expired private UDP seat still has a route")
	}
	if h.privatePlay.active(other, 2, "garden", v, a.scope.Hash, now.Add(privateMatchHeartbeatWindow)) {
		t.Fatal("idle transport extended its own heartbeat")
	}
}
