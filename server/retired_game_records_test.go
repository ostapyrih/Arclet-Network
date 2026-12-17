package main

import (
	"bytes"
	"context"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Use ordinary Production-mode /id/lobby with a disposable DB, not the
// scoped Development mux. Verify removal doesn't remove shared transports.
func verifyRetiredGameRecordsAndRuntime(t *testing.T, db *sql.DB, game string, v int) {
	t.Helper()
	t.Setenv("ARCLET_ENV", "production")
	device, token := secret(32), secret(32)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO consoles(device,owner_id) VALUES($1,2)", digest(device))
	exec("INSERT INTO profile_links(device,slot,account_id) VALUES($1,0,2)", digest(device))
	exec("INSERT INTO sessions(digest,account_id,device,slot,expires) VALUES($1,2,$2,0,now()+interval '1 hour')", digest(token), digest(device))
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identity(db, &hub{db: db}))
	post := func(q request, want int) result {
		t.Helper()
		q.Game, q.Device, q.Token = game, device, token
		b, e := json.Marshal(q)
		if e != nil {
			t.Fatal(e)
		}
		req := httptest.NewRequest("POST", "/api/v1/id/lobby", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: got %d want %d: %s", q.Action, w.Code, want, w.Body.String())
		}
		var out result
		if e = json.Unmarshal(w.Body.Bytes(), &out); e != nil {
			t.Fatal(e)
		}
		return out
	}
	var rev int64
	if e := db.QueryRow("SELECT revision FROM game_records WHERE game=$1 AND owner_id=2 AND collection='inventory' AND key='slot1'", game).Scan(&rev); e != nil {
		t.Fatal(e)
	}
	for _, action := range []string{"dataRead", "dataWrite", "dataList", "dataDelete"} {
		q := request{Action: action, Version: &v, Text: "inventory", Detail: "slot1"}
		if action == "dataWrite" || action == "dataDelete" {
			q.Job = rev
		}
		if action == "dataWrite" {
			q.Operation = "aa"
		}
		post(q, 401)
	}

	// The test WASM returns 1 and leaves byte 0 of arc_rpc input untouched.
	// The authenticated account low byte (2) is therefore the result.
	module := serviceWASMFixture(true, false)
	module[len(module)-2] = 1
	exec("UPDATE session_policy SET wasm=true WHERE game=$1 AND version=$2", game, v)
	exec("INSERT INTO match_modules(game,version,wasm) VALUES($1,$2,$3)", game, v, module)
	for _, method := range []string{"inventory", "shared_inventory"} {
		rpc := request{Action: "gameRPC", Version: &v, Text: method, Operation: "aa", Code: "unique_" + method[:3]}
		for i := 0; i < 2; i++ {
			if out := post(rpc, 200); out.Value != "02" {
				t.Fatalf("RPC result: %q", out.Value)
			}
		}
		rpc.Operation = "ab"
		post(rpc, 409)
	}
	var retained, private, shared string
	if err := db.QueryRow(`SELECT encode(a.value,'hex'),encode(b.value,'hex'),encode(c.value,'hex')
 FROM game_records a JOIN game_records b ON a.game=b.game AND a.owner_id=b.owner_id JOIN shared_rpc c ON c.game=a.game
 WHERE a.game=$1 AND a.owner_id=2 AND a.collection='inventory' AND a.key='slot1'
 AND b.collection='rpc' AND b.key='inventory' AND NOT b.public AND c.method='shared_inventory'`, game).Scan(&retained, &private, &shared); err != nil {
		t.Fatal(err)
	}
	if retained != "ee" || private != "02" || shared != "02" {
		t.Fatal("RPC must update only its own state")
	}

	if script := os.Getenv("ARCLET_STUDIO_MATCH_WIRE"); script != "" {
		verifyStudioMatchWire(t, db, game, v, device, token, script)
	}

	// One small real ARCS v1 backup, still uploaded/read independently.
	archive := []byte{'A', 'R', 'C', 'S', 1, 1, 1, 'a', 1, 0, 'x'}
	sum := sha512.Sum512(archive)
	hash := hex.EncodeToString(sum[:])
	begin := post(request{Action: "cloudBegin", Text: hash, Cursor: int64(len(archive))}, 200)
	if begin.Next <= 0 {
		t.Fatal("missing backup revision")
	}
	post(request{Action: "cloudPush", Job: begin.Next, Operation: hex.EncodeToString(archive)}, 200)
	post(request{Action: "cloudCommit", Job: begin.Next}, 200)
	if head := post(request{Action: "cloudHead"}, 200); head.Next != begin.Next || head.Value != hash {
		t.Fatal("wrong backup head")
	}
	if part := post(request{Action: "cloudPart", Job: begin.Next}, 200); part.Value != hex.EncodeToString(archive) {
		t.Fatal("backup round trip failed")
	}
	verifyRetiredGameRecordsDraft(t, db, game)
	t.Log("Production-mode public Records denied; retained row unchanged; private and shared WASM RPC and OS Save Backups worked")
}

// Optional cross-repo Studio integration. Test peer and both network sockets
// are restricted to loopback. Native game frames traverse Studio's real
// session bridge and the fixture Network HTTP handler.
func verifyStudioMatchWire(t *testing.T, db *sql.DB, game string, version int, device, token, script string) {
	t.Helper()
	if !filepath.IsAbs(script) {
		t.Fatal("Studio fixture needs an explicit local script")
	}
	socket, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	h := &hub{db: db, socket: socket, stop: make(chan struct{}), rooms: map[string]*match{}, routes: map[uint64]*match{}}
	defer h.shutdown()
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identity(db, h))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", script, srv.URL, game, fmt.Sprintf("%d.%d.%d", version>>16, version>>8&255, version&255))
	cmd.Stdin = strings.NewReader(device + "\n" + token + "\n")
	if e = cmd.Run(); e != nil {
		t.Fatalf("Studio live loopback fixture failed: %v", e)
	}
	t.Log("Studio bridge: actual Network room create/find/leave and WASM RPC; old frame IDs refused.")
}

// Draft retirement is owner-only and storage is rejected, not a way to turn
// anything back on. Reads hide the obsolete value without editing database
// history or making current-tool clients see it.
func verifyRetiredGameRecordsDraft(t *testing.T, db *sql.DB, game string) {
	t.Helper()
	const old = `{"storage":true,"matches":true}`
	if _, e := db.Exec("UPDATE developer_projects SET services=$2::jsonb WHERE game=$1", game, old); e != nil {
		t.Fatal(e)
	}
	cookie := secret(32)
	if _, e := db.Exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,1,now()+interval '1 hour')", digest(cookie)); e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/developer/services/{game}", serviceSettings(db))
	query := func(body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest("POST", "https://console.local/api/v1/developer/services/"+game, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("draft %s: %d != %d: %s", body, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	var view struct {
		Revision int64
		Services map[string]bool
		Manifest json.RawMessage
	}
	if e := json.Unmarshal(query("{}", 200), &view); e != nil || len(view.Services) != 1 || !view.Services["matches"] {
		t.Fatalf("unfiltered draft %+v %v", view, e)
	}
	patch := func(k string) string {
		b, _ := json.Marshal(map[string]any{"revision": view.Revision, "services": map[string]bool{k: true}})
		return string(b)
	}
	query(patch("storage"), 400)
	if e := json.Unmarshal(query(patch("runtime"), 200), &view); e != nil || len(view.Services) != 2 || !view.Services["runtime"] {
		t.Fatalf("incorrect draft flags %+v %v", view, e)
	}
	// No SDK services flags is a valid explicit draft patch. Round-trip a
	// new capability through the existing optional manifest, never via storage.
	empty := fmt.Sprintf(`{"revision":%d,"services":{},"manifest":{"type":"native","uses":{"features":["cloud-database"]}}}`, view.Revision)
	persisted := query(empty, 200)
	if e := json.Unmarshal(persisted, &view); e != nil || len(view.Services) != 2 || !view.Services["runtime"] ||
		!bytes.Contains(view.Manifest, []byte("cloud-database")) || bytes.Contains(persisted, []byte(`"storage"`)) {
		t.Fatalf("optional flags/feature did not round-trip: %+v %v", view, e)
	}
	restored := query("{}", 200)
	if !bytes.Contains(restored, []byte("cloud-database")) || bytes.Contains(restored, []byte(`"storage"`)) {
		t.Fatal("persisted draft reintroduced the retired flag")
	}
	var retained bool
	if e := db.QueryRow("SELECT (services->>'storage')::bool FROM developer_projects WHERE game=$1", game).Scan(&retained); e != nil || !retained {
		t.Fatal("historical settings should not be modified by deactivation")
	}
	t.Log("Developer draft omits old Records flag and rejects requests to set it; unrelated flags still save")
}
