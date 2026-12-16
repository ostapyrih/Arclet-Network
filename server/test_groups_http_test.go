package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTesterGroupsHTTP(t *testing.T) {
	dsn := os.Getenv("ARCLET_LISTING_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable migrated PostgreSQL")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(10)
	t.Setenv("ARCLET_ENV", "development")
	t.Setenv("DEVELOPER_BUILD_TOKEN", "")
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	type user struct {
		id          int64
		nick, token string
	}
	var ids []int64
	newUser := func() user {
		t.Helper()
		u := user{nick: "TG" + secret(7), token: secret(32)}
		if err := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", u.nick).Scan(&u.id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, u.id)
		exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '1 hour')", digest(u.token), u.id)
		return u
	}
	game := "test-group-" + secret(4)
	owner, tester, recipient, other, reviewer := newUser(), newUser(), newUser(), newUser(), newUser()
	defer func() {
		for _, q := range []string{"DELETE FROM commands WHERE game=$1", "DELETE FROM development_modules WHERE game=$1", "DELETE FROM developer_submissions WHERE project=$1", "DELETE FROM developer_builds WHERE project=$1", "DELETE FROM developer_projects WHERE game=$1"} {
			exec(q, game)
		}
		for _, id := range ids {
			for _, q := range []string{"DELETE FROM sessions WHERE account_id=$1", "DELETE FROM profile_links WHERE account_id=$1", "DELETE FROM consoles WHERE owner_id=$1", "DELETE FROM accounts WHERE id=$1"} {
				exec(q, id)
			}
		}
	}()
	exec("INSERT INTO developer_projects(game,owner_id,title) VALUES($1,$2,'A game')", game, owner.id)
	exec("INSERT INTO developer_testers(project,account_id) VALUES($1,$2)", game, tester.id)
	exec("INSERT INTO developer_reviewers(account_id) VALUES($1)", reviewer.id)
	device, deviceToken := secret(32), secret(32)
	var console int64
	if err := db.QueryRow("INSERT INTO consoles(device,owner_id) VALUES($1,$2) RETURNING number", digest(device), tester.id).Scan(&console); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO profile_links(device,slot,account_id) VALUES($1,0,$2)", digest(device), tester.id)
	exec("INSERT INTO sessions(digest,account_id,device,slot,expires) VALUES($1,$2,$3,0,now()+interval '1 hour')", digest(deviceToken), tester.id, digest(device))
	blobs := map[string][]byte{}
	build := func(label string, version int, published bool) string {
		blob := []byte(label)
		hash := fmt.Sprintf("%x", sha512.Sum512(blob))
		blobs[hash] = blob
		exec("INSERT INTO developer_builds(project,sha512,version,bytes,architectures,original_release) VALUES($1,$2,$3,$4,'ESP32',$5)", game, hash, version, len(blob), published)
		return hash
	}
	draft, hidden, published, reviewed := build("draft", 1, false), build("hidden", 2, false), build("published", 3, true), build("reviewed", 4, false)
	seed := bytes.Repeat([]byte{0x26}, 32)
	setPermit := func(hash string, now time.Time) {
		t.Helper()
		permit, start, end, err := issueTestPermit(seed, game, hash, now)
		if err != nil {
			t.Fatal(err)
		}
		exec("UPDATE developer_builds SET test_permit=$1,test_signed_at=$2,test_expires_at=$3 WHERE project=$4 AND sha512=$5",
			permit, start, end, game, hash)
	}
	setPermit(draft, time.Now().Add(-time.Hour))
	exec("INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets) VALUES($1,$2,'A game','','','','{}')", game, reviewed)
	exec("INSERT INTO development_modules VALUES($1,1,$2)", game, draft)
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hash := strings.TrimSuffix(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:], ".arc")
		if b, ok := blobs[hash]; ok {
			w.Write(b)
		} else {
			http.NotFound(w, r)
		}
	}))
	defer store.Close()
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identity(db, nil))
	mux.Handle("GET /api/v1/developer/builds/{game}/{hash}", developerBuildsWithStore(db, make(chan struct{}, 2), githubBuilds{api: store.URL, token: "test-only", client: store.Client()}))
	send := func(method, path, token string, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	endpoint := "/api/v1/id/developer"
	type fields = map[string]any
	act := func(a user, action string, f fields) *httptest.ResponseRecorder {
		if f == nil {
			f = fields{}
		}
		if action != "acceptInvite" {
			f["game"] = game
		}
		f["action"] = action
		return send("POST", endpoint, a.token, f)
	}
	check := func(r *httptest.ResponseRecorder, status int) result {
		t.Helper()
		if r.Code != status || r.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("got %d want %d: %s", r.Code, status, r.Body)
		}
		var out result
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	get := func(a user) []byte { return check(act(a, "get", nil), 200).Developer }
	dl := func(a user, hash string, status int) {
		t.Helper()
		r := send("GET", "/api/v1/developer/builds/"+game+"/"+hash, a.token, nil)
		if r.Code != status || status == 200 && !bytes.Equal(r.Body.Bytes(), blobs[hash]) {
			t.Fatalf("download: %d != %d (%s)", r.Code, status, r.Body)
		}
	}
	queue := func(hash string, status int) {
		t.Helper()
		check(act(tester, "testConsole", fields{"code": hash, "console": console}), status)
	}
	firmware := func(op string, f fields, status int) result {
		t.Helper()
		f["device"], f["token"] = device, deviceToken
		return check(send("POST", "/api/v1/id/"+op, "", f), status)
	}
	syncConsole := func() string {
		return string(firmware("sync?tests=1&testlease=1", fields{"action": "home", "games": map[string]int{}}, 200).Command)
	}
	checkDev := func(a user, want error) {
		t.Helper()
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		ver := 1
		if got := checkDevelopment(t.Context(), tx, a.id, request{Game: game, Version: &ver}); got != want {
			t.Fatalf("development access %v != %v", got, want)
		}
	}
	if data := get(tester); bytes.Contains(data, []byte(draft)) || !bytes.Contains(data, []byte(published)) {
		t.Fatalf("wrong tester list: %s", data)
	}
	dl(owner, draft, 200)
	dl(tester, draft, 404)
	dl(tester, published, 200)
	dl(reviewer, reviewed, 200)
	dl(reviewer, draft, 404)
	queue(draft, 401)
	checkDev(tester, errDenied)
	checkDev(owner, nil)
	var old int64
	if err := db.QueryRow(`INSERT INTO commands(device,requester,game,operation,state,expires,build_hash)
 VALUES($1,$2,$3,'test','running',now()+interval '30 minutes',$4) RETURNING id`, digest(device), tester.id, game, hidden).Scan(&old); err != nil {
		t.Fatal(err)
	}
	if r := syncConsole(); r != "{}" {
		t.Fatalf("old private draft issued: %s", r)
	}
	pkg := func(hash string, job int64, want int) {
		firmware("package?testlease=1", fields{"operation": "test", "game": game, "code": hash, "job": job}, want)
	}
	pkg(hidden, old, 401)
	check(act(tester, "publishTestBuild", fields{"code": draft}), 401)
	check(act(owner, "publishTestBuild", fields{"code": hidden}), 409)
	check(act(owner, "publishTestBuild", fields{"code": draft}), 200)
	check(act(owner, "publishTestBuild", fields{"code": draft}), 200)
	if data := get(tester); bytes.Contains(data, []byte(hidden)) || !bytes.Contains(data, []byte(draft)) {
		t.Fatalf("wrong shared list: %s", data)
	}
	dl(tester, draft, 200)
	job := check(act(tester, "testConsole", fields{"code": draft, "console": console}), 200).Next
	checkDev(tester, nil)
	if out := firmware("sync?tests=1", fields{"action": "home", "games": map[string]int{}}, 200); string(out.Command) != "{}" {
		t.Fatalf("legacy firmware got test command: %s", out.Command)
	}
	cmd := syncConsole()
	var reply struct {
		Hash, TestPermit string
		ServerTime       int64
	}
	if err := json.Unmarshal([]byte(cmd), &reply); err != nil || job < 1 || reply.Hash != draft ||
		reply.ServerTime < time.Now().Unix()-10 || reply.ServerTime > time.Now().Unix()+1 {
		t.Fatalf("shared draft wasn't issued: %s (%v)", cmd, err)
	}
	proof, err := hex.DecodeString(reply.TestPermit)
	if err != nil || len(proof) != 180 || !ed25519.Verify(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey), proof[:116], proof[116:]) {
		t.Fatal("console command lacked a valid test attestation")
	}
	firmware("package", fields{"operation": "test", "game": game, "code": draft, "job": job}, 401)
	pkg(draft, job, 503) // Authorized; only the real external package store is intentionally unconfigured.
	setPermit(draft, time.Now().Add(-testBuildLifetime-time.Hour))
	if r := syncConsole(); r != "{}" {
		t.Fatalf("expired test command issued: %s", r)
	}
	pkg(draft, job, 401)
	check(act(owner, "publishTestBuild", fields{"code": draft}), 409)
	dl(tester, draft, 404)
	dl(tester, published, 200)
	dl(owner, draft, 200)
	checkDev(tester, errDenied)
	if data := get(tester); !bytes.Contains(data, []byte(draft)) || !bytes.Contains(data, []byte(`"test_expired":true`)) {
		t.Fatalf("expired shared metadata missing: %s", data)
	}
	setPermit(draft, time.Now().Add(-time.Hour))
	check(act(owner, "uninvite", fields{"text": tester.nick}), 200)
	if r := syncConsole(); r != "{}" {
		t.Fatalf("removed member got a build: %s", r)
	}
	pkg(draft, job, 401)
	dl(tester, draft, 404)
	checkDev(tester, errDenied)

	type link struct {
		ID        int64
		Token     string
		ExpiresAt string `json:"expires_at"`
	}
	newInvite := func() link {
		t.Helper()
		var i link
		out := check(act(owner, "createInvite", nil), 200)
		if err := json.Unmarshal(out.Developer, &i); err != nil || !keyRE.MatchString(i.Token) || i.ID < 1 {
			t.Fatalf("invalid invite: %s", out.Developer)
		}
		if i.ExpiresAt != "" {
			t.Fatalf("invalid expiry: %s", i.ExpiresAt)
		}
		return i
	}
	groupUsed := func(want int, token string) {
		t.Helper()
		b := get(owner)
		var d struct {
			Group struct{ Used int } `json:"test_group"`
		}
		if err := json.Unmarshal(b, &d); err != nil || d.Group.Used != want || token != "" && bytes.Contains(b, []byte(token)) {
			t.Fatalf("wrong occupancy or leaked token: %s (%v)", b, err)
		}
	}
	accept := func(a user, i link) *httptest.ResponseRecorder {
		return act(a, "acceptInvite", fields{"code": i.Token})
	}
	race := func(a, b func() *httptest.ResponseRecorder) {
		t.Helper()
		ch := make(chan int, 2)
		go func() { ch <- a().Code }()
		go func() { ch <- b().Code }()
		x, y := <-ch, <-ch
		if x+y != 609 || x != 200 && y != 200 {
			t.Fatalf("race outcomes: %d, %d", x, y)
		}
	}
	i := newInvite()
	groupUsed(0, i.Token)
	check(accept(user{}, i), 401)
	check(accept(owner, i), 409)
	check(accept(recipient, link{Token: "BAD"}), 409)
	check(accept(recipient, i), 200)
	check(accept(other, i), 200)
	check(accept(recipient, i), 200)
	groupUsed(2, i.Token)
	check(act(owner, "revokeInvite", fields{"job": i.ID}), 200)
	check(accept(other, i), 409)
	groupUsed(2, "") // Revoking a link does not remove accepted people.
	active := newInvite()
	check(accept(tester, active), 409) // Removed user cannot rejoin with any bearer link.
	check(act(owner, "invite", fields{"text": tester.nick}), 200)
	check(accept(tester, active), 200)
	groupUsed(3, active.Token)
	legacy := secret(32)
	exec("INSERT INTO developer_test_invites(project,token_hash,expires_at) VALUES($1,$2,now()+interval '6 days')", game, digest(legacy))
	check(accept(other, link{Token: legacy}), 409) // Never silently widen a legacy invite.
	for range 28 {
		exec("INSERT INTO developer_testers(project,account_id) VALUES($1,$2)", game, newUser().id)
	}
	groupUsed(31, active.Token)
	left, right := newUser(), newUser()
	race(func() *httptest.ResponseRecorder { return accept(left, active) }, func() *httptest.ResponseRecorder { return accept(right, active) })
	groupUsed(32, active.Token)
	_ = newInvite() // Full membership does not block creating a link.
	check(act(owner, "uninvite", fields{"text": recipient.nick}), 200)
	check(accept(recipient, active), 409)
	check(act(owner, "invite", fields{"text": recipient.nick}), 200)
	groupUsed(32, active.Token)
}
