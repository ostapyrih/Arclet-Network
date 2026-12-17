package main

// Invoked by the existing isolated and opted-in PostgreSQL TestPrivateServiceFlow.
// Third DB is in that same disposable cluster; no real Network, users or secrets.
import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha512"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func verifyProductionCanaryFixture(t *testing.T, db, wrongDB *sql.DB, original []byte, seed []byte) {
	t.Helper()
	t.Setenv("ARCLET_ENV", "production")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	execSQL := func(q string, args ...any) { t.Helper(); _, err := db.Exec(q, args...); must(err) }
	const game = "cloud-db-canary"

	// Validate the real proposed additive DDL. It must not be used by Dev and
	// initially grants no access. This database is the fixture's production-mode DB.
	tx, err := db.Begin()
	must(err)
	for _, path := range []string{"../schema/production-canary/before.sql", "internal/clouddata/local.sql", "../schema/production-canary/after.sql"} {
		raw, e := os.ReadFile(path)
		must(e)
		_, e = tx.Exec(string(raw))
		must(e)
	}
	must(tx.Commit())
	pub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	if h, e := newProductionDatabaseCanary(t.Context(), db, false, nil, netip.Addr{}); h != nil || e != nil {
		t.Fatal("not off by default")
	}
	if h, e := newProductionDatabaseCanary(t.Context(), wrongDB, true, pub, netip.Addr{}); h != nil || e == nil {
		t.Fatal("non-production db accepted")
	}
	if h, e := newProductionDatabaseCanary(t.Context(), db, true, pub, netip.MustParseAddr("203.0.113.1")); h != nil || e == nil {
		t.Fatal("public peer not accepted")
	}

	blob := append([]byte(nil), original...)
	clear(blob[76:108])
	copy(blob[76:108], game)
	file := os.Getenv("ARCLET_PRODUCTION_CANARY_FIXTURE")
	if file != "" {
		blob, err = os.ReadFile(file)
		must(err)
	}
	pkg, err := inspectDeveloperPackage(game, blob)
	must(err)
	hash := fmt.Sprintf("%x", sha512.Sum512(blob))
	execSQL("INSERT INTO developer_projects(game,owner_id,title) VALUES($1,1,'Cloud Database Canary')", game)
	ownerWeb, testerWeb := secret(32), secret(32)
	execSQL("INSERT INTO sessions(digest,account_id,expires) VALUES($1,1,now()+interval '1 hour'),($2,2,now()+interval '1 hour')", digest(ownerWeb), digest(testerWeb))
	var permit []byte
	if file != "" {
		// The operator upload must pass the real current SDK inspection and AT28
		// issuer. The only substitute is THIS loopback private artifact store.
		t.Setenv("ARCLET_TEST_SIGNING_SEED", fmt.Sprintf("%x", seed))
		private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/":
				_, _ = w.Write([]byte(`{"private":true}`))
			case r.Method == http.MethodPut && r.URL.Path == "/contents/builds/"+game+"/"+hash+".arc":
				var entry struct{ Content []byte }
				if e := json.NewDecoder(r.Body).Decode(&entry); e != nil || !bytes.Equal(entry.Content, blob) {
					t.Error("private fixture storage received different bytes")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.WriteHeader(http.StatusCreated)
			default:
				t.Error("unexpected private fixture storage operation")
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		defer private.Close()
		handler := developerBuildsWithStore(db, make(chan struct{}, 1), githubBuilds{api: private.URL, token: "fixture-only", client: private.Client()})
		upload := httptest.NewRequest(http.MethodPost, "/api/v1/developer/builds/"+game, bytes.NewReader(blob))
		upload.SetPathValue("game", game)
		upload.Header.Set("Content-Type", "application/octet-stream")
		upload.AddCookie(&http.Cookie{Name: cookieName, Value: ownerWeb})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, upload)
		if rec.Code != 200 {
			t.Fatalf("real Testers upload rejected candidate: %d %s", rec.Code, rec.Body.String())
		}
		var capability struct {
			SHA512        string
			Compatibility *buildCompatibility
			Inspection    *packageInspection `json:"package_inspection"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &capability))
		if capability.SHA512 != hash || capability.Compatibility == nil ||
			capability.Compatibility.SDKVersion != currentGameSDK || capability.Inspection == nil || capability.Inspection.NativeABI != "0.1" {
			t.Fatal("real upload accepted different digest, SDK or ABI")
		}
		var begin, end time.Time
		must(db.QueryRow("SELECT test_permit,test_signed_at,test_expires_at FROM developer_builds WHERE project=$1 AND sha512=$2", game, hash).Scan(&permit, &begin, &end))
		_, err = verifyScopedPermit(pub, game, hash, permit, begin, end)
		must(err)
		t.Log("normal Developer Console upload accepted the released-SDK 0.1.3 canary, verified ABI 0.1 and issued exact AT28 from the fixture's test signer")
	} else {
		// Retain a completely self-contained test for ordinary repo checks.
		var begin, end *time.Time
		permit, begin, end, err = issueTestPermit(seed, game, hash, time.Now().Add(-time.Minute))
		must(err)
		execSQL("INSERT INTO developer_builds(project,version,bytes,architectures,sha512,policy,test_permit,test_signed_at,test_expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)", game, pkg.version, len(blob), pkg.arches, hash, pkg.policy, permit, begin, end)
	}
	execSQL("INSERT INTO arclet_cloud_data.cd_collections(environment,game,name,kind,schema_version,owner_limit,item_limit,byte_limit) VALUES('production',$1,'diagnostics','database',1,4,4,2048)", game)
	identityMux := http.NewServeMux()
	identityMux.Handle("POST /api/v1/id/{op}", identity(db, &hub{db: db}))
	id := func(op string, in request, cookie string, want int) result {
		t.Helper()
		p, err := json.Marshal(in)
		must(err)
		r := httptest.NewRequest(http.MethodPost, "/api/v1/id/"+op, bytes.NewReader(p))
		r.Header.Set("Content-Type", "application/json")
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
		}
		rec := httptest.NewRecorder()
		identityMux.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Fatalf("stock ID or Testers %s %s: %d != %d", op, in.Action, rec.Code, want)
		}
		var out result
		must(json.NewDecoder(rec.Body).Decode(&out))
		return out
	}
	type console struct {
		device, token, web string
		number             int64
		slot               int
	}
	pair := func(nick, web string, slot int) console {
		d := secret(32)
		first := id("start", request{Device: d, Slot: slot}, "", 200)
		id("approve", request{Code: first.Code}, web, 200)
		token := id("finish", request{Device: d, Slot: slot, Ticket: first.Ticket, Nick: nick}, "", 200).Token
		var number int64
		must(db.QueryRow("SELECT number FROM consoles WHERE device=$1", digest(d)).Scan(&number))
		return console{d, token, web, number, slot}
	}
	queue := func(link console) int64 {
		j := id("developer", request{Game: game, Action: "testConsole", Code: hash, Console: link.number}, link.web, 200).Next
		if j < 1 {
			t.Fatal("no stock Testers launch")
		}
		return j
	}
	pull := func(link console, job int64) {
		out := id("sync?tests=1&testlease=1", request{Device: link.device, Slot: link.slot, Token: link.token, Action: "home", Pull: true, Games: map[string]int64{}}, "", 200)
		var launched struct {
			ID               int64
			Hash, TestPermit string
		}
		must(json.Unmarshal(out.Command, &launched))
		if launched.ID != job || launched.Hash != hash || launched.TestPermit != fmt.Sprintf("%x", permit) {
			t.Fatal("stock console did not deliver exact signed Testers package")
		}
	}
	owner, tester := pair("GardenAuthor", ownerWeb, 1), pair("GardenTester", testerWeb, 0)
	otherOwnerDevice := pair("GardenAuthor", ownerWeb, owner.slot)
	ownerJob := queue(owner)
	proxy := netip.MustParseAddr("172.30.0.15")
	h, err := newProductionDatabaseCanary(t.Context(), db, true, pub, proxy)
	must(err)
	mux := http.NewServeMux()
	mux.Handle("GET "+productionDatabaseCanaryPath, h)
	mux.Handle("PUT "+productionDatabaseCanaryPath, h)
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	makeProbe := func(method string, link console, j int64) *http.Request {
		t.Helper()
		var p []byte
		if method == http.MethodPut {
			p = []byte(fmt.Sprintf(`{"source":"arclet-prod-device","launch":"%d"}`, j))
		}
		r, err := http.NewRequestWithContext(t.Context(), method, srv.URL+productionDatabaseCanaryPath, bytes.NewReader(p))
		must(err)
		r.Host = arcletProductionOrigin[len("https://"):]
		r.Header.Set("Authorization", "Bearer "+link.token)
		r.Header.Set("Arclet-Canary-Launch", strconv.FormatInt(j, 10))
		r.Header.Set("Arclet-Canary-Slot", strconv.Itoa(link.slot))
		r.Header.Set("Arclet-Canary-Build-SHA512", hash)
		if method == http.MethodPut {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Arclet-Schema", "1")
			r.Header.Set("Arclet-Revision", "0")
		}
		return r
	}
	call := func(r *http.Request, want int) (http.Header, []byte) {
		t.Helper()
		resp, err := srv.Client().Do(r)
		must(err)
		defer resp.Body.Close()
		doc, err := io.ReadAll(resp.Body)
		must(err)
		if resp.StatusCode != want {
			t.Fatalf("%s %d != %d", r.Method, resp.StatusCode, want)
		}
		return resp.Header, doc
	}
	id("developer", request{Game: game, Action: "invite", Text: "GardenAuthor"}, ownerWeb, 401)
	call(makeProbe(http.MethodPut, owner, ownerJob), 403) // absent operator grant
	execSQL("INSERT INTO arclet_cloud_data.production_native_probe(game,version,sha512,account_id,enabled,expires) VALUES($1,$2,$3,1,true,now()+interval '15 minutes')", game, pkg.version, hash)
	call(makeProbe(http.MethodPut, owner, ownerJob), 403) // queued and not shared
	pull(owner, ownerJob)
	call(makeProbe(http.MethodPut, owner, ownerJob), 403) // running but not explicitly shared
	id("developer", request{Game: game, Action: "publishTestBuild", Code: hash}, ownerWeb, 200)
	r := makeProbe(http.MethodPut, owner, ownerJob)
	r.Header.Set("Arclet-Canary-Build-SHA512", strings.Repeat("a", 128))
	call(r, 403)
	r = makeProbe(http.MethodPut, owner, ownerJob)
	r.Header.Set("Arclet-Canary-Slot", "0")
	call(r, 403)
	r = makeProbe(http.MethodPut, owner, ownerJob+1)
	call(r, 403)
	call(makeProbe(http.MethodPut, tester, ownerJob), 403)
	call(makeProbe(http.MethodPut, otherOwnerDevice, ownerJob), 403)
	r = makeProbe(http.MethodPut, owner, ownerJob)
	r.Header.Set("Arclet-Revision", "1")
	call(r, 403)
	r = makeProbe(http.MethodPut, owner, ownerJob)
	r.Header.Set("Content-Type", "text/plain")
	call(r, 403)
	r = makeProbe(http.MethodPut, owner, ownerJob)
	r.Header.Set("Cookie", "unrelated=123")
	call(r, 403)
	r = makeProbe(http.MethodPut, owner, ownerJob)
	r.URL.RawQuery = "game=other"
	call(r, 403)
	noGeneric, err := srv.Client().Get(srv.URL + "/api/v1/cloud-data/database/diagnostics")
	must(err)
	noGeneric.Body.Close()
	if noGeneric.StatusCode != 404 {
		t.Fatal("generic API exposed")
	}

	if driver := os.Getenv("ARCLET_PRODUCTION_CANARY_WIRE_DRIVER"); driver != "" {
		cert := filepath.Join(t.TempDir(), "local.pem")
		must(os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600))
		cmd := exec.CommandContext(t.Context(), driver, srv.URL, cert, strconv.FormatInt(ownerJob, 10), strconv.Itoa(owner.slot), hash)
		cmd.Stdin = strings.NewReader(owner.token + "\n")
		out, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(out)) != "result=0 put=204 get=200" {
			t.Fatalf("firmware C++ wire: %s (%v)", out, err)
		}
		t.Log("same C++ firmware policy wrote the fixed JSON over host TLS, then read the exact receipt")
	} else {
		hdr, _ := call(makeProbe(http.MethodPut, owner, ownerJob), 204)
		if hdr.Get("Arclet-Schema") != "1" || hdr.Get("Arclet-Revision") == "" {
			t.Fatal("missing CAS receipt")
		}
	}
	hdr, doc := call(makeProbe(http.MethodGet, owner, ownerJob), 200)
	var body map[string]string
	must(json.Unmarshal(doc, &body))
	if hdr.Get("Arclet-Schema") != "1" || hdr.Get("Arclet-Revision") == "" || hdr.Get("Content-Type") != "application/json" ||
		len(body) != 2 || body["launch"] != strconv.FormatInt(ownerJob, 10) || body["source"] != "arclet-prod-device" {
		t.Fatal("unexpected fixed marker")
	}
	call(makeProbe(http.MethodPut, owner, ownerJob), 409)

	// A bare forwarded header never proves provenance. The approved repo fixture
	// does not promise that the real deployment rewrites that header.
	for _, v := range []struct {
		peer, proto string
		status      int
	}{
		{"172.30.0.14:9", "https", 403}, {"172.30.0.15:9", "http", 403}, {"172.30.0.15:9", "https", 200},
	} {
		r := makeProbe(http.MethodGet, owner, ownerJob)
		r.TLS = nil
		r.RemoteAddr = v.peer
		r.Header.Set("X-Forwarded-Proto", v.proto)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != v.status {
			t.Fatalf("incorrect origin-peer gate: got %d expected %d", rec.Code, v.status)
		}
	}
	// Prove the current permit and group sharing bind requests, rather than a
	// stock signed launch remaining good forever. Only disposable fixture rows.
	wrongPermit := append([]byte(nil), permit...)
	wrongPermit[len(wrongPermit)-1] ^= 1
	execSQL("UPDATE developer_builds SET test_permit=$1 WHERE project=$2 AND sha512=$3", wrongPermit, game, hash)
	call(makeProbe(http.MethodGet, owner, ownerJob), 403)
	execSQL("UPDATE developer_builds SET test_permit=$1,test_shared=false WHERE project=$2 AND sha512=$3", permit, game, hash)
	call(makeProbe(http.MethodGet, owner, ownerJob), 403)
	id("developer", request{Game: game, Action: "publishTestBuild", Code: hash}, ownerWeb, 200)

	execSQL("UPDATE arclet_cloud_data.production_native_probe SET expires=now()-interval '1 second'")
	call(makeProbe(http.MethodGet, owner, ownerJob), 403)
	execSQL("UPDATE arclet_cloud_data.production_native_probe SET expires=now()+interval '15 minutes',enabled=false")
	call(makeProbe(http.MethodGet, owner, ownerJob), 403)
	execSQL("UPDATE arclet_cloud_data.production_native_probe SET enabled=true")
	id("sync?tests=1&testlease=1", request{Device: owner.device, Slot: owner.slot, Token: owner.token, Action: "home", Job: ownerJob, Outcome: "done", Games: map[string]int64{}}, "", 200)
	call(makeProbe(http.MethodGet, owner, ownerJob), 403)

	logoutJob := queue(owner)
	pull(owner, logoutJob)
	id("logout", request{Device: owner.device, Slot: owner.slot, Token: owner.token}, "", 200)
	call(makeProbe(http.MethodPut, owner, logoutJob), 403)

	// Membership remains mandatory for a non-owner; removal uses normal UI path.
	id("developer", request{Game: game, Action: "invite", Text: "GardenTester"}, ownerWeb, 200)
	execSQL("UPDATE arclet_cloud_data.production_native_probe SET account_id=2")
	testerJob := queue(tester)
	pull(tester, testerJob)
	call(makeProbe(http.MethodPut, tester, testerJob), 204)
	q := canaryRequest{session: digest(tester.token), build: hash, launch: testerJob, slot: tester.slot}
	lock, err := db.Begin()
	must(err)
	_, err = h.(*productionCanary).current(t.Context(), lock, q, true)
	must(err)
	for _, table := range []string{"sessions", "profile_links", "consoles", "commands", "developer_projects", "developer_builds", "developer_testers", "arclet_cloud_data.production_native_probe"} {
		_, err = db.Exec("SELECT FROM " + table + " FOR UPDATE NOWAIT")
		if e, ok := err.(interface{ SQLState() string }); !ok || e.SQLState() != "55P03" {
			lock.Rollback()
			t.Fatalf("missing mutation lock %s: %v", table, err)
		}
	}
	must(lock.Rollback())
	id("developer", request{Game: game, Action: "uninvite", Text: "GardenTester"}, ownerWeb, 200)
	call(makeProbe(http.MethodGet, tester, testerJob), 403)
	id("developer", request{Game: game, Action: "invite", Text: "GardenTester"}, ownerWeb, 200)
	call(makeProbe(http.MethodGet, tester, testerJob), 403)
	var count int
	must(db.QueryRow("SELECT count(*) FROM arclet_cloud_data.cd_objects WHERE environment='production' AND game=$1 AND name='diagnostics'", game).Scan(&count))
	if count != 2 {
		t.Fatalf("unexpected fixed canary row count %d", count)
	}
	t.Log("one-origin Production-mode canary: real pairing and Testers control plane, exact AT28 digest, owner+operator grant+shared build, separate current tester group, CAS, no generic route, locked revocation")
}
