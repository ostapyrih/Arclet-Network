package main

import (
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"net"
	"testing"
	"time"
)

func TestSignedCatalog(t *testing.T) {
	f := newSignedCatalogFixture(t, 0, 0)
	pub := f.root
	data := []byte("catalog")
	sig := f.certificate(data)
	if !verifyCatalog(pub, data, sig) || verifyCatalog(pub, []byte("modified"), sig) {
		t.Fatal("catalog signature")
	}
	for _, code := range [][]byte{nil, []byte("not wasm"), make([]byte, serviceModuleBytes+1), []byte("\x00asm\x01\x00\x00\x00\x04\x04\x01\x70\x00\x7f")} {
		if _, err := newVM(code); err == nil {
			t.Fatal("unexpected WASM accepted")
		}
	}
}

func TestMatchProof(t *testing.T) {
	h, err := beginHub(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer h.socket.Close()
	key := make([]byte, 32)
	rand.Read(key)
	fingerprint := sha512.Sum512(key)
	now := time.Now()
	s := &seat{key: key, last: now, id: le.Uint64(fingerprint[:8])}
	r := &match{config: &sessionConfig{capacity: 2}}
	r.players[0] = s
	b := make([]byte, 31)
	copy(b, fingerprint[:8])
	b[8] = 1
	b[12] = 1
	p := packet{now, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 12345}, b}
	h.handle(r, p, now)
	if s.addr != nil {
		t.Fatal("invalid tag")
	}
	copy(b[15:], tag(key, b[:15]))
	h.handle(r, p, now.Add(31*time.Second))
	if s.addr != nil {
		t.Fatal("expired ticket")
	}
	h.handle(r, p, now)
	if s.addr == nil {
		t.Fatal("proof rejected")
	}
	p.addr = &net.UDPAddr{Port: 23456}
	h.handle(r, p, now)
	if s.addr.Port != 12345 {
		t.Fatal("replay")
	}
	if h.tick(r, now.Add(16*time.Second)) != nil || r.players[0] == nil || r.players[0].addr != nil {
		t.Fatal("idle Sessions seat should lose its address but retain its reservation for resume")
	}
}

// Two exports with the SDK signatures. arc_buffer returns address zero.
// arc_event loops forever to exercise interpreter cancellation.
func TestMatchDeadline(t *testing.T) {
	code, err := hex.DecodeString("0061736d01000000010c026000017f60037f7f7f017f0303020001050401010104072303066d656d6f727902000a6172635f6275666665720000096172635f6576656e7400010a1002040041000b090003400c000b41000b")
	if err != nil {
		t.Fatal(err)
	}
	v, err := newVM(code)
	if err != nil {
		t.Fatal(err)
	}
	defer v.close()
	if _, err = v.call(3, 0, nil); err == nil || !v.module.IsClosed() {
		t.Fatal("did not stop runaway module")
	}
}
