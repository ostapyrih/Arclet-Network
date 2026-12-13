package main

import (
	"testing"
	"time"
)

func TestSessionPolicy(t *testing.T) {
	p := sessionPolicy{Max: 32, Relay: true}
	if !p.valid(catalogGame{}) || p.valid(catalogGame{Server: 1}) {
		t.Fatal("transport")
	}
	p.Save = true
	if p.valid(catalogGame{}) {
		t.Fatal("relay save")
	}
	p.WASM = true
	if !p.valid(catalogGame{Server: 1}) {
		t.Fatal("dual transport")
	}
	p.Max = 33
	if p.valid(catalogGame{Server: 1}) {
		t.Fatal("capacity")
	}
}
func TestSessionReconnectWindow(t *testing.T) {
	h := &hub{}
	r := &match{config: &sessionConfig{}, start: time.Now()}
	// An expired unclaimed ticket must release the final seat.
	r.players[0] = &seat{last: r.start}
	if h.tick(r, r.start.Add(31*time.Second)) != asleep {
		t.Fatal("session leaked")
	}
}
