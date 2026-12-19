package main

import (
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Called with the real signed launch fixture (two accounts, one signed test
// job, Store hardware alias and owner Development build) in a disposable DB.
func verifyScopedQueueLanes(t *testing.T, db *sql.DB, signer ed25519.PublicKey, prod, dev, test serviceLaunchRequest, storeK, devK, testK serviceBuildKey) {
	t.Helper()
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); must(e) }
	h, e := beginHub(db, 0)
	must(e)
	defer h.shutdown()
	for _, k := range []serviceBuildKey{storeK, devK, testK} {
		must(setServiceQueue(ctx, db, 1, k, true))
	}
	// Register a second exact Store digest at the same numeric version in this
	// fixture. This mirrors a previously served, immutable catalog revision.
	other := storeK
	other.SHA512 = strings.Repeat("e", 128)
	served := strings.Repeat("d", 128)
	tx, e := db.BeginTx(ctx, nil)
	must(e)
	must(recordServiceBuild(ctx, tx, serviceBuild{Key: other, Capacity: 2, Relay: true}))
	_, e = tx.Exec("INSERT INTO service_store_packages(game,version,build_sha512,served_sha512) VALUES($1,$2,$3,$4)", other.Game, other.Version, other.SHA512, served)
	must(e)
	must(tx.Commit())
	must(setServiceQueue(ctx, db, 1, other, true))
	if e = setServiceQueue(ctx, db, 2, other, false); !errors.Is(e, sql.ErrNoRows) {
		t.Fatalf("non-owner changed queue: %v", e)
	}
	mux := http.NewServeMux()
	mux.Handle("POST "+gameServicesPath, gameServicesHTTP(db, signer, h.gameServicesDispatch("localhost", 12345, h.scopedQueueRequest, nil)))
	mux.Handle("GET /api/v1/developer/matchmaking/{game}/analytics", queueAnalyticsHTTP(db))
	mux.Handle("POST /api/v1/developer/matchmaking/{game}", queueSettings(db))
	ownerToken, foreignToken := secret(32), secret(32)
	exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,1,now()+interval '1 hour'),($2,2,now()+interval '1 hour')", digest(ownerToken), digest(foreignToken))
	ownerHTTP := func(method, path, token, body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("owner %s %d expected %d: %s", method, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	url := "/api/v1/developer/matchmaking/" + prod.Game
	payload := fmt.Sprintf(`{"version":%d,"environment":"testers","buildSHA512":"%s","enabled":true}`, testK.Version, testK.SHA512)
	ownerHTTP("POST", url, ownerToken, payload, 204)
	ownerHTTP("POST", url, foreignToken, payload, 409)

	call := func(req serviceLaunchRequest, action, ticket string, want int) result {
		t.Helper()
		req.Action, req.Code, req.Text, req.Detail = action, ticket, "", ""
		raw, e := json.Marshal(req)
		must(e)
		httpReq := httptest.NewRequest("POST", gameServicesPath, strings.NewReader(string(raw)))
		httpReq.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httpReq)
		if w.Code != want {
			t.Fatalf("%s HTTP %d want %d: %s", action, w.Code, want, w.Body.String())
		}
		var v result
		if want == 200 {
			must(json.Unmarshal(w.Body.Bytes(), &v))
		}
		return v
	}
	assert := func(r result, want string) {
		t.Helper()
		if r.Queue == nil || r.Queue.State != want {
			t.Fatalf("want %s, got %+v", want, r.Queue)
		}
	}
	// Use the fixture's real signed seat count, not a smaller synthetic lobby.
	build, e := loadServiceBuild(ctx, db, storeK)
	must(e)
	var others []serviceLaunchRequest
	for idx := 2; idx < build.Capacity; idx++ {
		v := prod
		v.Device = secret(32)
		v.Token = secret(32)
		var id int64
		must(db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'s','h','r') RETURNING id", fmt.Sprintf("QueuePlayer%d", idx)).Scan(&id))
		exec("INSERT INTO consoles(device,owner_id) VALUES($1,$2)", digest(v.Device), id)
		exec("INSERT INTO profile_links(device,slot,account_id) VALUES($1,0,$2)", digest(v.Device), id)
		exec("INSERT INTO sessions(digest,account_id,device,slot,expires) VALUES($1,$2,$3,0,now()+interval '1 hour')", digest(v.Token), id, digest(v.Device))
		exec("INSERT INTO developer_testers(project,account_id) VALUES($1,$2)", testK.Game, id)
		assert(call(v, "queueJoin", "", 200), "waiting")
		must(db.QueryRow("INSERT INTO commands(device,requester,game,operation,state,expires,build_hash) VALUES($1,$2,$3,'test','running',now()+interval '10 minutes',$4) RETURNING id", digest(v.Device), id, testK.Game, testK.SHA512).Scan(&v.LaunchID))
		others = append(others, v)
	}

	a := call(prod, "queueJoin", "", 200)
	assert(a, "waiting")
	ta := a.Queue.Ticket
	b := call(test, "queueJoin", "", 200)
	assert(b, "waiting")
	tb := b.Queue.Ticket
	d := call(dev, "queueJoin", "", 200)
	assert(d, "waiting")
	alt := test
	alt.LaunchID = 0
	alt.Hash = served
	a2 := call(alt, "queueJoin", "", 200)
	assert(a2, "waiting")
	// Cross-lane poll/cancel from the *same account* cannot touch either queue.
	assert(call(dev, "queueCancel", ta, 200), "expired")
	assert(call(alt, "queuePoll", tb, 200), "expired")
	assert(call(prod, "queuePoll", ta, 200), "waiting")
	assert(call(dev, "queueCancel", d.Queue.Ticket, 200), "cancelled")
	fromStore := test
	fromStore.LaunchID = 0
	played := call(fromStore, "queueJoin", "", 200)
	assert(played, "assigned")
	cancelAfter := call(prod, "queueCancel", ta, 200)
	assert(cancelAfter, "assigned")
	if cancelAfter.Ticket != "" {
		t.Fatal("cancel issued a transport credential")
	}
	admitted := call(prod, "queuePoll", ta, 200)
	assert(admitted, "assigned")
	replay := call(prod, "queuePoll", ta, 200)
	if admitted.Lobby == nil || played.Lobby == nil || admitted.Lobby.Code != played.Lobby.Code || replay.Ticket != admitted.Ticket || admitted.Ticket == "" || admitted.Ticket == played.Ticket {
		t.Fatal("two accounts must share only same exact room with separate stable admissions")
	}
	// Revoke the first Testers player after join. A new valid Testers player
	// must not assign the stale waiter, even while their short UDP lease exists.
	ownerTest := prod
	must(db.QueryRow(`INSERT INTO commands(device,requester,game,operation,state,expires,build_hash)
 VALUES($1,1,$2,'test','running',now()+interval '10 minutes',$3) RETURNING id`, digest(prod.Device), testK.Game, testK.SHA512).Scan(&ownerTest.LaunchID))
	exec("DELETE FROM developer_testers WHERE project=$1 AND account_id=2", testK.Game)
	for _, v := range others {
		assert(call(v, "queueJoin", "", 200), "waiting")
	}
	first := call(ownerTest, "queueJoin", "", 200)
	assert(first, "waiting")
	call(test, "queuePoll", tb, 403)
	exec("INSERT INTO developer_testers(project,account_id) VALUES($1,2)", testK.Game)
	second := call(test, "queuePoll", tb, 200)
	assert(second, "assigned")
	first = call(ownerTest, "queuePoll", first.Queue.Ticket, 200)
	assert(first, "assigned")
	if first.Lobby.Code != second.Lobby.Code || first.Lobby.Code == admitted.Lobby.Code {
		t.Fatal("same Testers pair must get its own room")
	}
	for _, v := range []struct {
		k    serviceBuildKey
		m, c int64
	}{{storeK, int64(build.Capacity), 0}, {testK, int64(build.Capacity), 0}, {devK, 0, 1}, {other, 0, 0}} {
		row, e := readLaneAnalytics(ctx, db, 1, v.k, "24h")
		must(e)
		if row.Matched != v.m || row.Cancelled != v.c || row.BuildDigest != v.k.SHA512 || row.Environment != v.k.Environment {
			t.Fatalf("wrong lane histogram for %s: %+v", v.k.Environment, row)
		}
		path := fmt.Sprintf("%s/analytics?version=%d&window=24h&environment=%s&buildSHA512=%s", url, v.k.Version, v.k.Environment, v.k.SHA512)
		var got queueAnalytics
		must(json.Unmarshal(ownerHTTP("GET", path, ownerToken, "", 200), &got))
		if got.Available == nil || !*got.Available || got.Matched != v.m || got.Cancelled != v.c || got.BuildDigest != v.k.SHA512 {
			t.Fatal("owner HTTP metrics mismatch")
		}
		ownerHTTP("GET", path, foreignToken, "", 404)

		var data []byte
		must(db.QueryRow(serviceLaneQueueRowsSQL, v.k.Game, 1, v.k.Environment).Scan(&data))
	}
	// Removing a local grant is equivalent to its wall clock deadline.
	h.mu.RLock()
	room := h.rooms[first.Lobby.Code]
	h.mu.RUnlock()
	room.mu.Lock()
	seat := room.players[0]
	room.mu.Unlock()
	if h.roomSeatActive(room, seat, time.Now().Add(serviceRunWindow+time.Second)) {
		t.Fatal("expired service continuation still active")
	}
	must(maintainLaneQueues(ctx, db))
}
