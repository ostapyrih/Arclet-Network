package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"testing"
	"time"
)

func TestSignedCatalog(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	data := []byte("catalog")
	sig := append(append([]byte("ARSG"), pub[:4]...), ed25519.Sign(key, data)...)
	if !verifyCatalog(pub, data, sig) || verifyCatalog(pub, []byte("modified"), sig) {
		t.Fatal("catalog signature")
	}
	for _, code := range [][]byte{nil, []byte("not wasm"), make([]byte, 65537), []byte("\x00asm\x01\x00\x00\x00\x04\x04\x01\x70\x00\x7f")} {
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
	r := &match{start: now}
	r.players[0] = s
	b := make([]byte, 31)
	copy(b, fingerprint[:8])
	b[8] = 1
	b[12] = 1
	p := packet{&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 12345}, b}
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
	if h.tick(r, now.Add(16*time.Second)) == nil {
		t.Fatal("missing idle timeout")
	}
}

// This integration fixture uses a separate dev root only inside go test.
func TestDevCatalog(t *testing.T) {
	if os.Getenv("ARCLET_TEST_STORE") != "1" {
		t.Skip("requires disposable Compose DB and signed SDK catalog")
	}
	root, _ := hex.DecodeString("d6c25379baa83bbec745415700bdaa2ecff773b2627c6dd00475cf6ac43be06c")
	get := func(path string, limit int) ([]byte, error) { return os.ReadFile("/site/" + path) }
	db, err := sql.Open("postgres", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = syncModules(db, root, get); err != nil {
		t.Fatal(err)
	}
	var code []byte
	if err = db.QueryRow("SELECT wasm FROM match_modules WHERE game='online-race' AND version=256").Scan(&code); err != nil {
		t.Fatal(err)
	}
	data, _ := get("catalog.json", 0)
	var catalog struct{ Games []catalogGame }
	json.Unmarshal(data, &catalog)
	for _, g := range catalog.Games {
		if g.Server == 0 {
			continue
		}
		b, _ := get("games/"+g.ID+"-"+g.Version+".arc", 0)
		if _, _, err := extract(g, b); err != nil {
			t.Fatal(err)
		}
		b[99] ^= 1
		if _, _, err := extract(g, b); err == nil {
			t.Fatal("accepted altered package")
		}
	}
	a, err := newVM(code)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	b, err := newVM(code)
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	for i := 0; i < 2; i++ {
		if _, err = a.call(1, i, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = a.call(2, 1, []byte{1}); err != nil {
		t.Fatal(err)
	}
	x, _ := a.call(3, 0, nil)
	y, _ := b.call(3, 0, nil)
	if len(x) != 5 || len(y) != 5 || x[1] != 1 || y[1] != 0 {
		t.Fatal("shared match state")
	}
	if _, ok := a.module.Memory().Grow(5); ok {
		t.Fatal("unbounded memory")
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

func TestPublisherPolicy(t *testing.T) {
	if os.Getenv("ARCLET_TEST_STORE") != "1" {
		t.Skip("requires disposable Compose DB")
	}
	db, err := sql.Open("postgres", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	_, err = tx.Exec("INSERT INTO match_modules(game,version,wasm,capacity) VALUES('private-test',1,decode('0061736d01000000','hex'),12)")
	if err != nil {
		t.Fatal(err)
	}
	v := 1
	in := request{Game: "private-test", Version: &v, Action: "worldCreate", Text: "Test", Operation: "allow"}
	var out result
	if err = worldAction(t.Context(), tx, 1, in, &out); err != errConflict || out.CanCreate {
		t.Fatal("publisher policy bypassed", err)
	}
	in.Action = "worldList"
	if err = worldAction(t.Context(), tx, 1, in, &out); err != nil || out.Capacity != 12 || out.CanCreate {
		t.Fatal("wrong policy", err)
	}
}
