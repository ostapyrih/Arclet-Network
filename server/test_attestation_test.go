package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func TestTestPermit(t *testing.T) {
	seed := bytes.Repeat([]byte{0x26}, 32)
	game, hash := "microcity", strings.Repeat("3a", 64)
	now := time.Unix(1700000056, 1234567)
	permit, issued, expires, err := issueTestPermit(seed, game, hash, now)
	if err != nil || len(permit) != 180 || issued.Unix() != now.Unix() || !expires.Equal(issued.Add(672*time.Hour)) {
		t.Fatalf("permit format or deadline: %d %v %v %v", len(permit), issued, expires, err)
	}
	if string(permit[:4]) != "AT28" || int64(le.Uint64(permit[4:12])) != issued.Unix() ||
		int64(le.Uint64(permit[12:20])) != expires.Unix() || hex.EncodeToString(permit[20:84]) != hash ||
		string(bytes.TrimRight(permit[84:116], "\x00")) != game ||
		!ed25519.Verify(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey), permit[:116], permit[116:]) {
		t.Fatal("wrong wire encoding or invalid signing key")
	}
	permit[20] ^= 1
	if ed25519.Verify(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey), permit[:116], permit[116:]) {
		t.Fatal("tampered digest is still valid")
	}
}
