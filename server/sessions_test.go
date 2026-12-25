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
	e := &engine{}
	now := time.Now()
	r := &room{occupied: true, spec: roomSpec{Seats: 1}}
	// An expired unclaimed ticket must release the final seat.
	r.players[0] = &slot{admission: 1, last: now}
	if e.tick(r, now.Add(31*time.Second)) != asleep {
		t.Fatal("session leaked")
	}
}
