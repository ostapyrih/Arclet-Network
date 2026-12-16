package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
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
	get := func(_ context.Context, path string, limit int) ([]byte, error) {
		b, err := os.ReadFile("/site/" + path)
		if os.IsNotExist(err) {
			return nil, errStoreNotFound
		}
		return b, err
	}
	db, err := sql.Open("postgres", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = syncModules(context.Background(), db, root, get); err != nil {
		t.Fatal(err)
	}
	var code []byte
	if err = db.QueryRow("SELECT wasm FROM match_modules WHERE game='online-race' AND version=256").Scan(&code); err != nil {
		t.Fatal(err)
	}
	games, err := readStoreGames(context.Background(), root, get, func(g catalogSummary) bool { return g.Server == 1 })
	if err != nil || len(games) == 0 {
		t.Fatalf("expected signed v1 game details: %v", err)
	}
	for _, g := range games {
		b, _ := get(context.Background(), "games/"+g.ID+"-"+g.Version+".arc", 0)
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

func TestDevelopmentBuild(t *testing.T) {
	if os.Getenv("ARCLET_TEST_STORE") != "1" {
		t.Skip("requires disposable Compose DB")
	}
	blob, err := os.ReadFile("/site/games/session-lab-0.4.0.arc")
	if os.IsNotExist(err) {
		t.Skip("build session-lab first")
	}
	if err != nil {
		t.Fatal(err)
	}
	game := "private-lab"
	clear(blob[76:104])
	copy(blob[76:], game)
	pkg, err := inspectDeveloperPackage(game, blob)
	if err != nil || pkg.policy != 0x5301080f {
		t.Fatal(pkg, err)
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
	var owner int64
	if err = tx.QueryRow("SELECT id FROM accounts ORDER BY id LIMIT 1").Scan(&owner); err == sql.ErrNoRows {
		t.Skip("no local users")
	} else if err != nil {
		t.Fatal(err)
	}
	hash := sha512.Sum512(blob)
	req := request{Game: game, Code: hex.EncodeToString(hash[:]), Version: &pkg.version}
	if _, err = tx.Exec("INSERT INTO developer_projects(game,owner_id,title) VALUES($1,$2,'test')", game, owner); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("INSERT INTO developer_builds(project,version,bytes,architectures,sha512,policy) VALUES($1,$2,$3,$4,$5,$6)", game, pkg.version, len(blob), pkg.arches, req.Code, pkg.policy); err != nil {
		t.Fatal(err)
	}
	fetch := func(context.Context, string, string) ([]byte, error) { return blob, nil }
	t.Setenv("ARCLET_ENV", "production")
	if activateTest(t.Context(), tx, owner, req, fetch) != errDenied {
		t.Fatal("production accepted private build")
	}
	t.Setenv("ARCLET_ENV", "development")
	if err = activateTest(t.Context(), tx, owner, req, fetch); err != nil {
		t.Fatal(err)
	}
	if checkDevelopment(t.Context(), tx, owner+1, req) != errDenied {
		t.Fatal("outsider allowed")
	}
	if err = checkDevelopment(t.Context(), tx, owner, req); err != nil {
		t.Fatal(err)
	}
	req.Action = "sessionCreate"
	req.Device = "test"
	req.Limit = 8
	req.Operation = "wasm"
	if err = authorizeSession(t.Context(), tx, owner, req, &result{}); err != nil {
		t.Fatal(err)
	}
	req.Limit = 9
	if authorizeSession(t.Context(), tx, owner, req, &result{}) != errConflict {
		t.Fatal("capacity ignored")
	}
}
