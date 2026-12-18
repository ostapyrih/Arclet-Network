package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	osExec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGameCloudProxyPin(t *testing.T) {
	cfg := gameCloudConfig{host: "arclet.local", proxy: netip.MustParseAddr("127.0.0.1"), proxyKey: strings.Repeat("a", 64)}
	r := httptest.NewRequest("GET", "http://arclet.local/api/v1/cloud-data/database/c/k", nil)
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("X-Forwarded-Proto", "https")
	if cfg.transport(r) {
		t.Fatal("untrusted header was sufficient")
	}
	r.Header.Set(gameCloudInlet, cfg.proxyKey)
	if !cfg.transport(r) {
		t.Fatal("pinned authenticated ingress failed")
	}
	r.RemoteAddr = "127.0.0.2:1234"
	if cfg.transport(r) {
		t.Fatal("wrong ingress peer")
	}
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Add(gameCloudInlet, cfg.proxyKey)
	if cfg.transport(r) {
		t.Fatal("duplicated ingress proof")
	}
}

func verifyPrimaryGameCloud(t *testing.T, db *sql.DB) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); must(e) }
	t.Setenv("ARCLET_ENV", "production")
	t.Setenv("ARCLET_ENABLE_GAME_CLOUD_DATA", "1")
	if mountConfiguredGameCloud(db, http.NewServeMux()) == nil {
		t.Fatal("missing explicit schema was allowed")
	}
	var count int
	must(db.QueryRow("SELECT count(*) FROM arclet_cloud_data.cd_objects").Scan(&count))
	if count != 2 {
		t.Fatal("canary fixture not populated")
	}
	var persisted string
	snapshot := func() string {
		var v string
		must(db.QueryRow(`SELECT coalesce(string_agg(revision::text||':'||document::text,';' ORDER BY revision),'') FROM arclet_cloud_data.cd_objects`).Scan(&v))
		return v
	}
	persisted = snapshot()
	schema, e := os.ReadFile("../schema/game_cloud_data.sql")
	must(e)
	devSchema, e := os.ReadFile("../migrations/045_game_cloud_development.sql")
	must(e)
	// Installation without the optional schema stays opt-in.
	_, e = db.Exec(string(devSchema))
	must(e)
	var optionalSchema bool
	must(db.QueryRow("SELECT to_regnamespace('arclet_game_cloud') IS NOT NULL").Scan(&optionalSchema))
	if optionalSchema {
		t.Fatal("migration provisioned the optional schema")
	}
	// Exercise upgrade of the already deployed two-realm schema.
	fresh, e := db.Begin()
	must(e)
	_, e = fresh.Exec(string(schema))
	must(e)
	must(fresh.Rollback())
	legacy := strings.ReplaceAll(string(schema), "environment IN ('development','testers','production')", "environment IN ('testers','production')")
	legacy = strings.ReplaceAll(legacy, "\n OR (environment='development' AND review IS NULL AND job IS NULL AND sha512=private_sha512)", "")
	legacy = strings.ReplaceAll(legacy, " owner_id bigint REFERENCES", " owner_id bigint NOT NULL REFERENCES")
	legacy = strings.ReplaceAll(legacy, "CONSTRAINT cd_object_scope_key UNIQUE NULLS NOT DISTINCT", "PRIMARY KEY")
	lines := strings.Split(legacy, "\n")
	for i, l := range lines {
		if strings.Contains(l, " shared boolean ") || strings.Contains(l, " access_rules jsonb") ||
			strings.Contains(l, " rules_revision bigint") || strings.Contains(l, " CONSTRAINT cd_rules_shape") ||
			strings.Contains(l, " CONSTRAINT cd_shared_needs_rules") {
			lines[i] = ""
		}
	}
	legacy = strings.Join(lines, "\n")
	blockStart, blockEnd := strings.Index(legacy, "CREATE TABLE arclet_game_cloud.cd_local_blocks"), strings.Index(legacy, "CREATE TABLE arclet_game_cloud.game_leases")
	legacy = legacy[:blockStart] + legacy[blockEnd:]
	legacy = strings.ReplaceAll(legacy, " files_enabled boolean NOT NULL DEFAULT false,\n files_epoch bigint NOT NULL DEFAULT 0 CHECK(files_epoch>=0),\n", "")
	legacy = strings.ReplaceAll(legacy, "session bytea NOT NULL REFERENCES public.sessions(digest) ON DELETE CASCADE,\n kind text NOT NULL DEFAULT 'database' CHECK(kind IN ('database','files')),\n PRIMARY KEY(session,kind),", "session bytea PRIMARY KEY REFERENCES public.sessions(digest) ON DELETE CASCADE,")
	legacy = strings.ReplaceAll(legacy, "kind text NOT NULL CHECK(kind IN ('database','files'))", "kind text NOT NULL CHECK(kind='database')")
	legacy = strings.ReplaceAll(legacy, " CONSTRAINT cd_files_need_rules CHECK (kind<>'files' OR access_rules IS NOT NULL),\n", "")
	legacy = strings.ReplaceAll(legacy, "CHECK((kind='database' AND byte_limit IN (65536,67108864)) OR (kind='files' AND byte_limit IN (4194304,67108864)))", "CHECK(byte_limit=65536)")
	payload, scope := strings.Index(legacy, " bytes integer NOT NULL,"), strings.Index(legacy, " CONSTRAINT cd_object_scope_key")
	// The legacy fixture's primary key has no constraint name.
	if scope < 0 {
		scope = strings.Index(legacy, " PRIMARY KEY (environment,game,name,kind,owner_id,key)")
	}
	legacy = legacy[:payload] + " bytes integer NOT NULL CHECK(bytes BETWEEN 1 AND 4096),\n document jsonb NOT NULL CHECK(jsonb_typeof(document)='object'),\n sha256 bytea CHECK(sha256 IS NULL),\n" + legacy[scope:]

	rulesMigration, e := os.ReadFile("../migrations/046_game_cloud_rules.sql")
	must(e)
	moduleMigration, e := os.ReadFile("../migrations/047_game_cloud_module_rpc.sql")
	must(e)
	tx, e := db.Begin()
	must(e)
	defer tx.Rollback()
	_, e = tx.Exec(legacy)
	must(e)
	_, e = tx.Exec(string(devSchema))
	must(e)
	_, e = tx.Exec(string(rulesMigration))
	must(e)
	_, e = tx.Exec(string(moduleMigration))
	must(e)
	for _, filename := range []string{"048_game_cloud_files_storage.sql", "049_game_cloud_files_leases.sql", "050_game_cloud_files_capacity.sql", "051_game_cloud_database_capacity.sql"} {
		patch, e := os.ReadFile("../migrations/" + filename)
		must(e)
		_, e = tx.Exec(string(patch))
		must(e)
	}
	must(tx.Commit())
	t.Setenv("ARCLET_ENV", "production")
	t.Setenv("ARCLET_ENABLE_GAME_CLOUD_DATA", "")
	disabled := http.NewServeMux()
	must(mountConfiguredGameCloud(db, disabled))
	for _, p := range []string{gameCloudLaunchPath, gameCloudDBPath + "inventory/slot1"} {
		_, pattern := disabled.Handler(httptest.NewRequest("POST", p, nil))
		if pattern != "" {
			t.Fatal("default mounted")
		}
	}

	game, v := "test-game", 0x010203
	fixture := os.Getenv("ARCLET_GAME_CLOUD_NATIVE_ARC")
	sdkFixture, sdkPatch := sessionsGameSDK, uint16(9)
	if fixture != "" {
		game, v = "database-demo", 0x000100
		sdkFixture, sdkPatch = currentGameSDK, 6
	}
	exec("INSERT INTO developer_projects(game,owner_id,title) VALUES($1,1,'Cloud Test')", game)
	native := func(version uint32) []byte {
		return compatibilityFixture(true, func(b []byte) {
			copy(b[76:108], make([]byte, 32))
			copy(b[76:108], game)
			le.PutUint32(b[36:], version)
			le.PutUint32(b[56:], le.Uint32(b[56:])|1<<9)
			le.PutUint16(b[332:], sdkPatch)
			le.PutUint16(b[338:], 43)
			le.PutUint16(b[344:], 43)
			le.PutUint16(b[346:], 0)
		})
	}
	packageBytes := native(uint32(v))
	if fixture != "" {
		fromDisk, e := os.ReadFile(fixture)
		must(e)
		if len(fromDisk) > 2<<20 {
			t.Fatal("oversized local build fixture")
		}
		packageBytes = fromDisk
	}
	inspected, e := inspectNewBuildUpload(game, packageBytes)
	must(e)
	if inspected.version != v || inspected.compatibility.SDKVersion != sdkFixture ||
		inspected.compatibility.Floor != "0.1.43" || inspected.arches != "ESP32, ESP32-S3" && fixture != "" {
		t.Fatal("wrong package/SDK/floor at strict upload gate")
	}
	comp, e := json.Marshal(inspected.compatibility)
	must(e)
	if !bytes.Contains(comp, []byte("cloud-database")) {
		t.Fatal("package did not derive Cloud Data capability")
	}

	// Test the actual owner upload endpoint and its canonical persisted digest,
	// AT28 issuer and release metadata. Only private GitHub artifact storage is
	// replaced with a controlled loopback sink validating exact uploaded bytes.
	attestation := randBytesForServiceFixture()
	t.Setenv("ARCLET_TEST_SIGNING_SEED", hex.EncodeToString(attestation))
	digestBuild := fmt.Sprintf("%x", sha512.Sum512(packageBytes))
	storeV := v + 1
	storePkg := native(uint32(storeV))
	storeInspected, e := inspectNewBuildUpload(game, storePkg)
	must(e)
	storeVersionText := fmt.Sprintf("%d.%d.%d", storeV>>16, storeV>>8&255, storeV&255)
	storePrivate := fmt.Sprintf("%x", sha512.Sum512(storePkg))
	artifact := map[string][]byte{
		"/contents/builds/" + game + "/" + digestBuild + ".arc":  packageBytes,
		"/contents/builds/" + game + "/" + storePrivate + ".arc": storePkg,
	}
	privateSink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/" {
			_, _ = w.Write([]byte(`{"private":true}`))
			return
		}
		raw, known := artifact[r.URL.Path]
		if r.Method == "PUT" && known {
			var upload struct{ Content []byte }
			if e := json.NewDecoder(r.Body).Decode(&upload); e != nil || !bytes.Equal(upload.Content, raw) {
				t.Error("private fixture storage got different bytes")
				w.WriteHeader(400)
				return
			}
			w.WriteHeader(201)
			return
		}
		t.Error("unexpected private fixture storage operation")
		w.WriteHeader(400)
	}))
	defer privateSink.Close()
	ownerCookie, testCookie := secret(32), secret(32)
	exec(`INSERT INTO sessions(digest,account_id,expires) VALUES($1,1,now()+interval '1 hour'),($2,2,now()+interval '1 hour')`, digest(ownerCookie), digest(testCookie))
	h := developerBuildsWithStore(db, make(chan struct{}, 1), githubBuilds{api: privateSink.URL, token: "fixture-only", client: privateSink.Client()})
	upload := func(blob []byte, digest string, pkg developerPackage) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/developer/builds/"+game, bytes.NewReader(blob))
		req.SetPathValue("game", game)
		req.Header.Set("Content-Type", "application/octet-stream")
		req.AddCookie(&http.Cookie{Name: cookieName, Value: ownerCookie})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("actual owner upload did not accept exact SDK package bytes: %d %s", w.Code, w.Body.String())
		}
		var receipt struct {
			SHA512        string
			Compatibility *buildCompatibility
			Inspection    *packageInspection `json:"package_inspection"`
		}
		must(json.Unmarshal(w.Body.Bytes(), &receipt))
		if receipt.SHA512 != digest || receipt.Compatibility == nil || receipt.Compatibility.SDKVersion != sdkFixture ||
			receipt.Compatibility.Floor != "0.1.43" || receipt.Inspection == nil || receipt.Inspection.NativeABI != "0.1" {
			t.Fatal("actual upload receipt did not confirm exact build")
		}
		var permit []byte
		var start, end time.Time
		must(db.QueryRow("SELECT test_permit,test_signed_at,test_expires_at FROM developer_builds WHERE project=$1 AND sha512=$2 AND version=$3", game, digest, pkg.version).Scan(&permit, &start, &end))
		_, e := verifyScopedPermit(ed25519.NewKeyFromSeed(attestation).Public().(ed25519.PublicKey), game, digest, permit, start, end)
		must(e)
	}
	upload(packageBytes, digestBuild, inspected)
	upload(storePkg, storePrivate, storeInspected)
	t.Logf("real owner upload handler accepted exact SDK %s bytes and issued verifiable fixture AT28; private artifact sink remained local", sdkFixture)
	var review int64
	must(db.QueryRow(`INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets,status)
 VALUES($1,$2,'test','','test','','{}','published') RETURNING id`, game, storePrivate).Scan(&review))

	// Verified index/page/detail, signed by the separate catalog publisher.
	// The actual public digest differs from the private uploaded file.
	storeRoot, storeSigning, e := ed25519.GenerateKey(rand.Reader)
	must(e)
	storeHash := strings.Repeat("a", 128)
	variant := strings.Repeat("b", 128)
	catalogRev := strings.Repeat("1", 64)
	path := "v1/" + catalogRev
	docs := map[string]string{
		"v1/index.json":                   fmt.Sprintf(`{"format":1,"revision":%q,"date":"2026-12-17","pages":1,"total":1}`, catalogRev),
		path + "/pages/1.json":            fmt.Sprintf(`{"format":1,"revision":%q,"page":1,"games":[{"id":%q,"version":%q}]}`, catalogRev, game, storeVersionText),
		path + "/games/" + game + ".json": fmt.Sprintf(`{"format":1,"revision":%q,"game":{"id":%q,"version":%q,"sha512":%q,"size":512,"build_sha512":%q,"review_id":%d,"downloads":{"esp32s3":{"sha512":%q,"size":512}}}}`, catalogRev, game, storeVersionText, storeHash, storePrivate, review, variant),
	}
	cfg := gameCloudConfig{db: db, signer: ed25519.NewKeyFromSeed(attestation).Public().(ed25519.PublicKey)}
	moduleV := v + 2
	moduleCode := mailboxWasm(fixtureModuleOperation)
	modulePkg := make([]byte, 132+len(moduleCode)+72)
	copy(modulePkg, "ACL0")
	le.PutUint32(modulePkg[8:], 24)
	le.PutUint32(modulePkg[16:], 100)
	le.PutUint32(modulePkg[20:], 1)
	copy(modulePkg[24:], "ARCM")
	le.PutUint32(modulePkg[32:], uint32(moduleV))
	copy(modulePkg[72:100], game)
	modulePkg[100] = 128
	le.PutUint32(modulePkg[108:], 132)
	le.PutUint32(modulePkg[112:], uint32(len(moduleCode)))
	copy(modulePkg[132:], moduleCode)
	moduleDigest := fmt.Sprintf("%x", sha512.Sum512(modulePkg))
	exec(`INSERT INTO developer_builds(project,sha512,version,bytes,architectures,policy,original_release,compatibility)
 VALUES($1,$2,$3,$4,'ESP32',0,false,$5)`, game, moduleDigest, moduleV, len(modulePkg), string(comp))
	cfg.moduleFetch = func(_ context.Context, path string, limit int) ([]byte, error) {
		if path != game+"/"+moduleDigest+".arc" || len(modulePkg) > limit {
			return nil, errDenied
		}
		return modulePkg, nil
	}

	cfg.filesInspect = func(_ context.Context, r io.Reader) error { _, e := io.Copy(io.Discard, r); return e }
	cfg.catalog = func(ctx context.Context, id string) (catalogGame, error) {
		return verifiedAchievementCatalog(ctx, id, storeRoot, func(ctx context.Context, name string, limit int) ([]byte, error) {
			raw, ok := docs[strings.TrimSuffix(name, ".sig")]
			if !ok {
				return nil, errStoreNotFound
			}
			if strings.HasSuffix(name, ".sig") {
				body := append(append([]byte("ARSG"), storeRoot[:4]...), ed25519.Sign(storeSigning, []byte(raw))...)
				return body, nil
			}
			if len(raw) > limit {
				return nil, errConflict
			}
			return []byte(raw), nil
		})
	}
	// Existing authenticated Developer Console and Testers/device APIs are
	// used to authorize the build and queue/claim the actual running command.
	browser := os.Getenv("ARCLET_ISOLATED_CLOUD_BROWSER") == "1"
	var mux http.ServeMux
	srv := httptest.NewTLSServer(&mux)
	defer srv.Close()
	cfg.host = strings.TrimPrefix(srv.URL, "https://")
	mux.Handle("POST /api/v1/id/{op}", identity(db, &hub{db: db}, cfg.legacyCloudRPC))
	must(mountGameCloud(&mux, cfg))
	if browser {
		mux.HandleFunc("GET /developer/games/{game}/{$}", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "../web/index.html") })
		mux.Handle("GET /id/", http.StripPrefix("/id/", http.FileServer(http.Dir("../web/dist"))))
		mux.Handle("POST /api/v1/developer/services/{game}", serviceSettings(db))
	}

	call := func(method, path, bearer, cookie string, body []byte, rev string, want int, binary ...bool) ([]byte, http.Header) {
		t.Helper()
		r, e := http.NewRequestWithContext(t.Context(), method, srv.URL+path, bytes.NewReader(body))
		must(e)
		if body != nil || rev != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if len(binary) != 0 && method == http.MethodPut {
			sum := sha256.Sum256(body)
			r.Header.Set("Content-Type", "application/octet-stream")
			r.Header.Set("Arclet-Sha256", hex.EncodeToString(sum[:]))
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if rev != "" {
			r.Header.Set("Arclet-Revision", rev)
			r.Header.Set("Arclet-Schema", "1")
		}
		if cookie != "" {
			r.Header.Set("Origin", srv.URL)
			r.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
		}
		res, e := srv.Client().Do(r)
		must(e)
		defer res.Body.Close()
		data, e := io.ReadAll(io.LimitReader(res.Body, 65537))
		must(e)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d != %d %s", method, path, res.StatusCode, want, data)
		}
		return data, res.Header
	}
	control := func(cookie, realm, action, name string, want int) []byte {
		t.Helper()
		b, e := json.Marshal(gameCloudOwnerAction{Environment: realm, Action: action, Name: name})
		must(e)
		out, _ := call("POST", "/api/v1/developer/cloud-data/"+game, "", cookie, b, "", want)
		return out
	}
	id := func(cookie, op string, req request, want int) result {
		t.Helper()
		b, e := json.Marshal(req)
		must(e)
		raw, _ := call("POST", "/api/v1/id/"+op, "", cookie, b, "", want)
		var out result
		must(json.Unmarshal(raw, &out))
		return out
	}
	newDevice := func(web, nick string) (device, session string, n int64) {
		device = secret(32)
		pair := id("", "start", request{Device: device, Slot: 0}, 200)
		id(web, "approve", request{Code: pair.Code}, 200)
		session = id("", "finish", request{Device: device, Slot: 0, Ticket: pair.Ticket, Nick: nick}, 200).Token
		must(db.QueryRow("SELECT number FROM consoles WHERE device=$1", digest(device)).Scan(&n))
		return
	}
	device, session, console := newDevice(testCookie, "GardenTester")
	ownerDevice, ownerSession, ownerConsole := newDevice(ownerCookie, "GardenAuthor")
	v0, zero, signedV := v, 0, storeV
	zjob := int64(0)
	base := gameCloudLaunch{Game: game, Version: &signedV, Device: device, Slot: &zero, Job: &zjob, SHA512: storeHash}
	launch := func(req gameCloudLaunch, session string, want int) string {
		t.Helper()
		b, e := json.Marshal(req)
		must(e)
		raw, _ := call("POST", gameCloudLaunchPath, session, "", b, "", want)
		if want != 200 {
			return ""
		}
		var got struct {
			Credential string
			ExpiresIn  int
		}
		must(json.Unmarshal(raw, &got))
		if !strings.HasPrefix(got.Credential, gameCloudToken) || got.ExpiresIn <= 0 || got.ExpiresIn > gameCloudSeconds {
			t.Fatal("wrong lease scope/lifetime")
		}
		return got.Credential
	}
	ownerCLI, testCLI := secret(32), secret(32)
	exec("INSERT INTO developer_cli_tokens(digest,account_id) VALUES($1,1),($2,2)", digest(ownerCLI), digest(testCLI))
	launch(base, session, 403) // Owner must explicitly enable Cloud Data.
	control(testCookie, "testers", "create", "inventory", 403)
	if data := control(ownerCookie, "testers", "status", "", 200); !bytes.Contains(data, []byte(`"enabled":false`)) {
		t.Fatal("new project did not start disabled")
	}
	call("POST", "/api/v1/developer/cloud-data/"+game, testCLI, "", []byte(`{"environment":"testers","action":"enable"}`), "", 403)
	for _, realm := range []string{"development", "testers", "production"} {
		control(ownerCookie, realm, "create", "inventory", 200)
		control(ownerCookie, realm, "create", "inventory", 409)
		if realm != "production" {
			control(ownerCookie, realm, "enable", "", 200)
		}
		call("POST", "/api/v1/developer/cloud-data/"+game, ownerCLI, "", []byte(fmt.Sprintf(`{"environment":%q,"action":"enable"}`, realm)), "", 200)
	}
	id(ownerCookie, "developer", request{Action: "publishTestBuild", Game: game, Code: digestBuild}, 200)
	id(ownerCookie, "developer", request{Action: "invite", Game: game, Text: "GardenTester"}, 200)
	testJob := id(testCookie, "developer", request{Action: "testConsole", Console: console, Game: game, Code: digestBuild}, 200).Next
	if testJob <= 0 {
		t.Fatal("no Testers job")
	}
	test := base
	test.Job, test.SHA512, test.Version = &testJob, digestBuild, &v0
	launch(test, session, 403) // queued is not running
	sync := request{Game: game, Token: session, Device: device, Action: "home", Pull: true, Games: map[string]int64{}, PrivateTests: true}
	out := id("", "sync?tests=1&testlease=1", sync, 200)
	if !bytes.Contains(out.Command, []byte(`"testPermit"`)) {
		t.Fatal("device did not claim Testers job")
	}
	broken := test
	broken.Device = ownerDevice
	launch(broken, session, 403)
	launch(test, testCookie, 403)
	launch(test, ownerSession, 403)
	broken = test
	broken.Job = nil
	launch(broken, session, 400)
	broken = test
	broken.SHA512 = storeHash
	launch(broken, session, 403)
	storeOnly := base
	storeOnly.SHA512 = storePrivate
	launch(storeOnly, session, 403) // Public signed digest differs from private upload.
	if file := os.Getenv("ARCLET_GAME_CLOUD_NATIVE_HARNESS"); file != "" {
		runGameCloudNative(t, file, srv, test, session)
	}
	testLease := launch(test, session, 200)
	lock, e := db.Begin()
	must(e)
	_, e = cfg.verify(t.Context(), lock, testLease)
	if e != nil {
		_ = lock.Rollback()
		t.Fatal("trusted write scope not stable")
	}
	for _, table := range []string{"sessions", "profile_links", "consoles", "commands", "developer_projects", "developer_builds", "developer_testers", "arclet_game_cloud.game_access", "arclet_game_cloud.game_leases"} {
		_, e = db.Exec("SELECT FROM " + table + " FOR UPDATE NOWAIT")
		if pg, ok := e.(interface{ SQLState() string }); !ok || pg.SQLState() != "55P03" {
			_ = lock.Rollback()
			t.Fatalf("no matching revocation lock from runtime on %s", table)
		}
	}
	must(lock.Rollback())

	key := gameCloudDBPath + "inventory/slot1"
	call("GET", key, session, "", nil, "", 403)
	call("PUT", key, testLease, "", []byte("[]"), "0", 400)
	call("PUT", key, testLease, "", []byte(`{"p":"`+strings.Repeat("q", clouddata.MaxGameDocumentBytes)+`"}`), "0", 413)
	call("PUT", key, testLease, "", []byte(`{"nested":[{"dup":1,"d\u0075p":2}]}`), "0", 400)
	initial := []byte(`{"t":5}`)
	_, heads := call("PUT", key, testLease, "", initial, "0", 204)
	tRev := heads.Get("Arclet-Revision")
	if tRev == "" || heads.Get("Arclet-Schema") != "1" {
		t.Fatal("missing CAS headers")
	}
	call("PUT", key, testLease, "", initial, "0", 409)
	got, _ := call("GET", key, testLease, "", nil, "", 200)
	if string(got) != `{"t": 5}` {
		t.Fatalf("Testers JSON mismatch: %s", got)
	}
	for i := 1; i < 8; i++ {
		call("PUT", fmt.Sprintf("%s/inventory/record%d", strings.TrimSuffix(gameCloudDBPath, "/"), i), testLease, "", initial, "0", 204)
	}
	// Verify quota enforcement with a small explicit fixture; defaults are larger.
	exec("UPDATE arclet_game_cloud.cd_collections SET owner_limit=8 WHERE environment='testers' AND game=$1 AND kind='database' AND name='inventory'", game)
	quota, _ := call("PUT", gameCloudDBPath+"inventory/too-many", testLease, "", initial, "0", 429)
	if !bytes.Contains(quota, []byte("quota_owner")) {
		t.Fatal("wrong quota")
	}
	exec("UPDATE arclet_game_cloud.cd_collections SET owner_limit=$2 WHERE environment='testers' AND game=$1 AND kind='database' AND name='inventory'", game, clouddata.GameDocumentsOwnerItems)

	call("GET", "/api/v1/cloud-data/files/inventory/slot1", testLease, "", nil, "", 403)
	if data := control(ownerCookie, "testers", "status", "", 200); !bytes.Contains(data, []byte(`"items":8`)) || bytes.Contains(data, []byte("slot1")) {
		t.Fatal("owner usage leaked raw state or missing")
	}
	rulesPath := strings.Replace(gameCloudOwnerPath, "{game}", game, 1)
	const rulesJSON = `{"version":1,"read":"signedIn","create":"signedIn","update":"isServer","delete":"isServer","validate":{"fields":{"score":{"type":"integer","required":true,"min":0,"max":100}}}}`
	rulesCommand := func(action string, rev int) []byte {
		return []byte(fmt.Sprintf(`{"environment":"testers","action":%q,"name":"shared-score","shared":true,"rulesRevision":%d,"rules":%s}`, action, rev, rulesJSON))
	}
	call("POST", rulesPath, testCLI, "", rulesCommand("apply-rules", 0), "", 403)
	call("POST", rulesPath, ownerCLI, "", rulesCommand("validate-rules", 0), "", 200)
	keyShared := gameCloudDBPath + "shared-score/round1"
	call("GET", keyShared, testLease, "", nil, "", 403)
	call("POST", rulesPath, ownerCLI, "", rulesCommand("apply-rules", 0), "", 200)
	call("POST", rulesPath, ownerCLI, "", rulesCommand("apply-rules", 0), "", 409)
	call("PUT", keyShared, testLease, "", []byte(`{"score":101}`), "0", 400)
	_, sh := call("PUT", keyShared, testLease, "", []byte(`{"score":29}`), "0", 204)
	call("PUT", keyShared, testLease, "", []byte(`{"score":42}`), sh.Get("Arclet-Revision"), 403)
	call("DELETE", keyShared, testLease, "", nil, sh.Get("Arclet-Revision"), 403)
	call("GET", keyShared, testLease, "", nil, "", 200)
	var sharedRows int
	must(db.QueryRow("SELECT count(*) FROM arclet_game_cloud.cd_objects WHERE name='shared-score' AND owner_id IS NULL").Scan(&sharedRows))
	if sharedRows != 1 {
		t.Fatal("shared document incorrectly bound to player")
	}
	t.Run("owner-document-manager", func(t *testing.T) {
		req := func(cookie string, in consoleFileRequest, want int) []byte {
			t.Helper()
			b, e := json.Marshal(in)
			must(e)
			r, e := http.NewRequestWithContext(t.Context(), "POST", srv.URL+strings.Replace(gameCloudOwnerPath, "{game}", game, 1), bytes.NewReader(b))
			must(e)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", srv.URL)
			r.Header.Set("Arclet-Console-Documents", "1")
			r.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
			resp, e := srv.Client().Do(r)
			must(e)
			defer resp.Body.Close()
			got, e := io.ReadAll(resp.Body)
			must(e)
			if resp.StatusCode != want {
				t.Fatalf("%s: %d != %d %s", in.Action, resp.StatusCode, want, got)
			}
			return got
		}
		c := consoleFileRequest{Environment: "testers", Collection: "inventory", Action: "list"}
		req(testCookie, c, 403)
		var rows struct{ Files []clouddata.ConsoleFile }
		must(json.Unmarshal(req(ownerCookie, c, 200), &rows))
		if len(rows.Files) != 0 {
			t.Fatal("owner list disclosed a player's private documents")
		}
		c.Action, c.Key = "download", "slot1"
		req(ownerCookie, c, 404)
		c.Action, c.Key, c.Schema, c.Revision = "upload", "big-document", 1, "0"
		prefix, suffix := "{\"blob\": \"", "\"}"
		raw := prefix + strings.Repeat("x", clouddata.MaxGameDocumentBytes-len(prefix)-len(suffix)) + suffix
		c.Document = json.RawMessage(raw)
		var rev struct{ Revision string }
		must(json.Unmarshal(req(ownerCookie, c, 200), &rev))
		req(ownerCookie, c, 409)
		c.Action, c.Schema, c.Revision, c.Document = "download", 0, "", nil
		var doc struct{ DocumentText, Revision string }
		must(json.Unmarshal(req(ownerCookie, c, 200), &doc))
		if len(doc.DocumentText) != clouddata.MaxGameDocumentBytes || doc.Revision != rev.Revision {
			t.Fatal("large JSON round trip mismatch")
		}
		c.Environment = "production"
		req(ownerCookie, c, 404)
		c.Environment, c.Action, c.Schema, c.Revision = "testers", "delete", 1, rev.Revision
		req(ownerCookie, c, 200)
	})
	if browser {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		cmd := osExec.CommandContext(ctx, "python3", "../tests/primary_cloud_browser.py", srv.URL, game)
		cmd.Stdin = strings.NewReader(ownerCookie)
		out, e := cmd.CombinedOutput()
		cancel()
		if e != nil {
			t.Fatalf("primary Cloud Data browser failed: %v: %s", e, out)
		}
		t.Log(string(out))
	}
	base.SHA512 = variant
	storeLease := launch(base, session, 200)
	call("GET", key, testLease, "", nil, "", 403)  // one active lease per authenticated slot session
	call("GET", key, storeLease, "", nil, "", 404) // same account/key/collection not a fallback
	_, heads = call("PUT", key, storeLease, "", []byte(`{"s":8}`), "0", 204)
	sRev := heads.Get("Arclet-Revision")
	got, _ = call("GET", key, storeLease, "", nil, "", 200)
	if string(got) != `{"s": 8}` {
		t.Fatal("Store readback mismatch")
	}
	call("DELETE", key, storeLease, "", nil, tRev, 409)
	other := base
	other.Device = ownerDevice
	otherLease := launch(other, ownerSession, 200)
	call("GET", key, otherLease, "", nil, "", 404)
	call("DELETE", key, storeLease, "", nil, sRev, 204)
	call("GET", key, storeLease, "", nil, "", 404)
	testLease = launch(test, session, 200)
	call("GET", key, testLease, "", nil, "", 200)
	control(ownerCookie, "testers", "disable", "", 200)
	call("GET", key, testLease, "", nil, "", 403)
	control(ownerCookie, "testers", "enable", "", 200)
	call("GET", key, testLease, "", nil, "", 403)
	testLease = launch(test, session, 200)
	id(ownerCookie, "developer", request{Action: "uninvite", Game: game, Text: "GardenTester"}, 200)
	call("GET", key, testLease, "", nil, "", 403)
	launch(test, session, 403)
	ownerJob := id(ownerCookie, "developer", request{Action: "testConsole", Console: ownerConsole, Game: game, Code: digestBuild}, 200).Next
	sync.Device, sync.Token = ownerDevice, ownerSession
	id("", "sync?tests=1&testlease=1", sync, 200)
	ownTest := test
	ownTest.Device, ownTest.Job = ownerDevice, &ownerJob
	// One owner/slot/collection/key, with three independent realms.
	local := ownTest
	local.Job, local.Developer = &zjob, true
	if file := os.Getenv("ARCLET_GAME_CLOUD_NATIVE_HARNESS"); file != "" {
		runGameCloudNative(t, file, srv, local, ownerSession)
		runGameCloudNative(t, file, srv, other, ownerSession)
	}
	devLease := launch(local, ownerSession, 200)
	call("GET", key, devLease, "", nil, "", 404)
	call("PUT", key, devLease, "", []byte(`{"d":3}`), "0", 204)
	got, _ = call("GET", key, devLease, "", nil, "", 200)
	if string(got) != `{"d": 3}` {
		t.Fatal("Development readback mismatch")
	}
	t.Run("files-launch", func(t *testing.T) {
		fileControl := func(cookie, realm, action, name string, rules json.RawMessage, want int) {
			t.Helper()
			in := gameCloudOwnerAction{Environment: realm, Kind: "files", Action: action, Name: name, Rules: rules}
			if rules != nil {
				shared, rev := false, int64(0)
				in.Shared, in.RulesRevision = &shared, &rev
			}
			raw, e := json.Marshal(in)
			must(e)
			call("POST", "/api/v1/developer/cloud-data/"+game, "", cookie, raw, "", want)
		}
		fileV := v + 3
		filePkg := compatibilityFixture(true, func(b []byte) {
			clear(b[76:108])
			copy(b[76:108], game)
			le.PutUint32(b[36:], uint32(fileV))
			le.PutUint32(b[56:], le.Uint32(b[56:])|cloudFilesFeatureBit)
			le.PutUint16(b[332:], 9)
			le.PutUint16(b[338:], 48)
			le.PutUint16(b[344:], 48)
			le.PutUint16(b[346:], 0)
		})
		fileInfo, e := inspectNewBuildUpload(game, filePkg)
		must(e)
		fileMeta, e := json.Marshal(fileInfo.compatibility)
		must(e)
		fileHash := fmt.Sprintf("%x", sha512.Sum512(filePkg))
		exec(`INSERT INTO developer_builds(project,sha512,version,bytes,architectures,policy,original_release,compatibility)
 VALUES($1,$2,$3,$4,'ESP32',0,false,$5)`, game, fileHash, fileV, len(filePkg), string(fileMeta))
		fileLaunch := local
		fileLaunch.Kind, fileLaunch.SHA512, fileLaunch.Version = "files", fileHash, &fileV
		launch(fileLaunch, ownerSession, 403)
		fileControl(testCookie, "development", "enable", "", nil, 403)
		fileControl(ownerCookie, "development", "enable", "", nil, 200)
		invalid := fileLaunch
		invalid.SHA512, invalid.Version = local.SHA512, local.Version
		launch(invalid, ownerSession, 403)
		invalid.Kind = "blob"
		launch(invalid, ownerSession, 400)
		fileRules := json.RawMessage(`{"version":1,"read":"isOwner","create":"isOwner","update":"isOwner","delete":"isOwner","validate":{"file":{"maxBytes":16,"contentTypes":["text/plain"]}}}`)
		fileControl(ownerCookie, "development", "apply-rules", "uploads", fileRules, 200)
		path := gameCloudFilesPath + "uploads/primary"
		fileLease := launch(fileLaunch, ownerSession, 200)
		call("GET", key, devLease, "", nil, "", 200)
		call("GET", key, fileLease, "", nil, "", 403)
		call("GET", path, devLease, "", nil, "", 403)
		call("PUT", path, fileLease, "", []byte("hello"), "0", 204, true)
		v, _ := call("GET", path, fileLease, "", nil, "", 200)
		if string(v) != "hello" {
			t.Fatalf("Files readback = %q", v)
		}

		t.Run("owner-file-manager", func(t *testing.T) {
			request := func(origin, cookie, bearer string, in consoleFileRequest, want int) []byte {
				t.Helper()
				raw, e := json.Marshal(in)
				must(e)
				r, e := http.NewRequestWithContext(t.Context(), "POST", srv.URL+"/api/v1/developer/cloud-data/"+game, bytes.NewReader(raw))
				must(e)
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Arclet-Console-Files", "1")
				r.Header.Set("Origin", origin)
				if cookie != "" {
					r.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
				}
				if bearer != "" {
					r.Header.Set("Authorization", "Bearer "+bearer)
				}
				res, e := srv.Client().Do(r)
				must(e)
				defer res.Body.Close()
				out, e := io.ReadAll(res.Body)
				must(e)
				if res.StatusCode != want {
					t.Fatalf("%s: %d != %d %s", in.Action, res.StatusCode, want, out)
				}
				return out
			}
			own := func(in consoleFileRequest, want int) []byte { return request(srv.URL, ownerCookie, "", in, want) }
			list := consoleFileRequest{Environment: "development", Collection: "uploads", Action: "list"}
			request(srv.URL, testCookie, "", list, 403)
			request(srv.URL, ownerSession, "", list, 403)
			request(srv.URL, "", fileLease, list, 403)
			request("https://separate.invalid", ownerCookie, "", list, 403)
			var rows struct{ Files []clouddata.ConsoleFile }
			must(json.Unmarshal(own(list, 200), &rows))
			if len(rows.Files) != 1 || rows.Files[0].Key != "primary" || rows.Files[0].Type != "text/plain" {
				t.Fatalf("owner list = %+v", rows.Files)
			}
			store := list
			store.Environment = "production"
			own(store, 403)
			read := list
			read.Action, read.Key = "download", "primary"
			var downloaded struct {
				Bytes    []byte
				Revision string
			}
			must(json.Unmarshal(own(read, 200), &downloaded))
			if string(downloaded.Bytes) != "hello" {
				t.Fatal("owner download mismatch")
			}
			put := list
			put.Action, put.Key, put.Revision, put.Schema = "upload", "asset", "0", 1
			put.Bytes = []byte("0123456789ABCDEFG")
			own(put, 400)
			put.Bytes = []byte("new asset")
			var c struct{ Revision string }
			must(json.Unmarshal(own(put, 200), &c))
			own(put, 409)
			put.Revision, put.Bytes = c.Revision, []byte("updated")
			must(json.Unmarshal(own(put, 200), &c))
			got, _ := call("GET", gameCloudFilesPath+"uploads/asset", fileLease, "", nil, "", 200)
			if string(got) != "updated" {
				t.Fatal("device cannot read same updated file")
			}
			remove := put
			remove.Action, remove.Bytes = "delete", nil
			own(remove, 409)
			remove.Revision = c.Revision
			own(remove, 200)
			read.Key = "asset"
			own(read, 404)
			// A second player's private row remains invisible, even though its
			// existence counts toward collection quota in the owner summary.
			exec(`INSERT INTO arclet_game_cloud.cd_objects(environment,game,name,kind,owner_id,key,schema_version,bytes,sha256)
SELECT environment,game,name,kind,2,'other_player',schema_version,bytes,sha256
 FROM arclet_game_cloud.cd_objects WHERE environment='development' AND game=$1 AND name='uploads' AND key='primary'`, game)
			must(json.Unmarshal(own(list, 200), &rows))
			if len(rows.Files) != 1 || rows.Files[0].Key != "primary" {
				t.Fatal("other player's private file leaked")
			}
			read.Key = "other_player"
			own(read, 404)
			// Shared collections are managed independently of game-client CRUD
			// rules, which are still enforced on the same game path.
			shared, zeroRevision := true, int64(0)
			raw, _ := json.Marshal(gameCloudOwnerAction{Environment: "development", Kind: "files", Action: "apply-rules", Name: "public_assets",
				Shared: &shared, RulesRevision: &zeroRevision, Rules: json.RawMessage(`{"version":1,"read":"signedIn","create":false,"update":false,"delete":false,"validate":{"file":{"maxBytes":16,"contentTypes":["text/plain"]}}}`)})
			call("POST", strings.Replace(gameCloudOwnerPath, "{game}", game, 1), "", ownerCookie, raw, "", 200)
			put.Collection, put.Key, put.Revision, put.Bytes = "public_assets", "shared_asset", "0", []byte("owner asset")
			own(put, 200)
			call("PUT", gameCloudFilesPath+"public_assets/client_asset", fileLease, "", []byte("client"), "0", 403, true)
			got, _ = call("GET", gameCloudFilesPath+"public_assets/shared_asset", fileLease, "", nil, "", 200)
			if string(got) != "owner asset" {
				t.Fatal("shared owner asset not readable by game")
			}

			// The larger server/Console limit is real, rather than a label. A
			// file at the new ceiling round-trips with exact bytes.
			raw, _ = json.Marshal(gameCloudOwnerAction{Environment: "development", Kind: "files", Action: "apply-rules", Name: "large-assets",
				Shared: &shared, RulesRevision: &zeroRevision, Rules: json.RawMessage(`{"version":1,"read":"signedIn","validate":{"file":{"maxBytes":8388608,"contentTypes":["text/plain"]}}}`)})
			call("POST", strings.Replace(gameCloudOwnerPath, "{game}", game, 1), "", ownerCookie, raw, "", 200)
			var collectionBytes int
			must(db.QueryRow("SELECT byte_limit FROM arclet_game_cloud.cd_collections WHERE environment='development' AND game=$1 AND kind='files' AND name='large-assets'", game).Scan(&collectionBytes))
			if collectionBytes != clouddata.GameFilesCollectionBytes {
				t.Fatalf("Files collection limit = %d", collectionBytes)
			}
			put.Collection, put.Key, put.Revision, put.Bytes = "large-assets", "large_map", "0", bytes.Repeat([]byte("x"), clouddata.MaxGameFileBytes)
			must(json.Unmarshal(own(put, 200), &c))
			read.Collection, read.Key = put.Collection, put.Key
			must(json.Unmarshal(own(read, 200), &downloaded))
			if !bytes.Equal(put.Bytes, downloaded.Bytes) {
				t.Fatal("large Console download mismatch")
			}
			remove = put
			remove.Action, remove.Bytes, remove.Revision = "delete", nil, c.Revision
			own(remove, 200)
		})
		fileControl(ownerCookie, "testers", "enable", "", nil, 200)
		fileControl(ownerCookie, "development", "disable", "", nil, 200)
		call("GET", path, fileLease, "", nil, "", 403)
		fileControl(ownerCookie, "development", "enable", "", nil, 200)
		call("GET", path, fileLease, "", nil, "", 403)
		call("GET", path, launch(fileLaunch, ownerSession, 200), "", nil, "", 200)
		call("GET", key, devLease, "", nil, "", 200)
	})

	badLocal := local
	badLocal.Device = device
	launch(badLocal, session, 403)
	badLocal = local
	badLocal.SHA512 = strings.Repeat("c", 128)
	launch(badLocal, ownerSession, 403)
	badLocal = local
	badLocal.Job = &ownerJob
	launch(badLocal, ownerSession, 400)
	ownerStore := launch(other, ownerSession, 200)
	call("GET", key, ownerStore, "", nil, "", 404)
	call("GET", keyShared, ownerStore, "", nil, "", 403)
	ownLease := launch(ownTest, ownerSession, 200)
	call("GET", key, ownLease, "", nil, "", 404)
	sharedGot, _ := call("GET", keyShared, ownLease, "", nil, "", 200)
	if string(sharedGot) != `{"score": 29}` {
		t.Fatal("second account did not see the same shared object")
	}
	// Switching back recovers only this owner's Dev data, even after both other launches.
	devLease = launch(local, ownerSession, 200)
	got, _ = call("GET", key, devLease, "", nil, "", 200)
	if string(got) != `{"d": 3}` {
		t.Fatal("Dev data changed across other realm launches")
	}
	// Same authenticated Cloud Database launch, exact uploaded module bytes,
	// no accepted server bit or operation in a native game request.
	moduleLaunch := local
	moduleLaunch.Version, moduleLaunch.SHA512 = &moduleV, moduleDigest
	moduleLease := launch(moduleLaunch, ownerSession, 200)
	moduleRules := []byte(`{"environment":"development","action":"apply-rules","name":"module-only","shared":true,"rulesRevision":0,"rules":{"version":1,"read":"signedIn","create":"isServer","update":"isServer","delete":"isServer","validate":{"fields":{"score":{"type":"integer","required":true,"min":0,"max":100}}}}}`)
	call("POST", rulesPath, ownerCLI, "", moduleRules, "", 200)
	moduleKey := gameCloudDBPath + "module-only/round1"
	call("PUT", moduleKey, moduleLease, "", []byte(`{"score":37}`), "0", 403)
	call("GET", moduleKey, moduleLease, "", nil, "", 404)
	const nativeNonce = "fixture9012"
	nativeModuleRPC := request{Action: "gameRPC", Text: "cdb_award", Code: nativeNonce, Token: ownerSession, Device: ownerDevice, Slot: *moduleLaunch.Slot, Game: game, Version: &moduleV}
	badNative := nativeModuleRPC
	badNative.Version = &v
	id("", "lobby", badNative, 403)
	outNative := id("", "lobby", nativeModuleRPC, 200)
	if outNative.Value != hex.EncodeToString([]byte("true")) {
		t.Fatal("existing native Services RPC did not return module result")
	}
	_, firstResult := call("GET", moduleKey, moduleLease, "", nil, "", 200)
	replayed := id("", "lobby", nativeModuleRPC, 200)
	_, secondResult := call("GET", moduleKey, moduleLease, "", nil, "", 200)
	if outNative.Value != replayed.Value || firstResult.Get("Arclet-Revision") != secondResult.Get("Arclet-Revision") {
		t.Fatal("replay duplicated module write")
	}
	collision := nativeModuleRPC
	collision.Text = "cdb_other"
	id("", "lobby", collision, 409)
	devLease = launch(local, ownerSession, 200)
	control(ownerCookie, "development", "disable", "", 200)
	call("GET", key, devLease, "", nil, "", 403)
	control(ownerCookie, "development", "enable", "", 200)
	call("GET", key, devLease, "", nil, "", 403)
	ownLease = launch(ownTest, ownerSession, 200)
	exec("UPDATE arclet_game_cloud.game_leases SET valid_until=statement_timestamp()-interval '1 second'")
	call("GET", key, ownLease, "", nil, "", 403)
	storeLease = launch(base, session, 200)
	exec("UPDATE developer_submissions SET status='approved' WHERE id=$1", review)
	call("GET", key, storeLease, "", nil, "", 403)
	launch(base, session, 403)
	var kept int
	must(db.QueryRow("SELECT count(*) FROM arclet_game_cloud.cd_objects WHERE environment='testers'").Scan(&kept))
	if kept != 9 {
		t.Fatal("test data lost or leaked")
	}
	if snapshot() != persisted {
		t.Fatal("generic service modified canary data")
	}
	t.Run("files-storage", func(t *testing.T) { verifyPrimaryFilesStorage(t, db, game) })
	t.Log("same primary: owner config, actual Testers queue + device claim, signed Store catalog/variant launch, owner Development grants, readbacks and three-realm isolation, CAS, expired/removed permissions")
}

// Optional C++ portable SDK/OS wire test. Keep credentials out of argv and
// logs. The OS/SDK artifact is built and reviewed separately.
func runGameCloudNative(t *testing.T, binary string, srv *httptest.Server, launch gameCloudLaunch, paired string) {
	t.Helper()
	if !filepath.IsAbs(binary) || !strings.HasPrefix(srv.URL, "https://127.0.0.1:") {
		t.Fatal("native fixture uses only its explicit lab executable and loopback TLS")
	}
	ca := filepath.Join(t.TempDir(), "loopback.pem")
	if e := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	args := []string{srv.URL, ca, launch.Game, fmt.Sprint(*launch.Version), launch.SHA512, fmt.Sprint(*launch.Slot), fmt.Sprint(*launch.Job), "inventory", "wire-smoke"}
	if launch.Developer {
		args = append(args, "developer")
	}
	cmd := osExec.CommandContext(ctx, binary, args...)
	cmd.Stdin = strings.NewReader(launch.Device + "\n" + paired + "\n")
	// Do not surface potentially sensitive response bodies or credentials.
	if e := cmd.Run(); e != nil {
		t.Fatalf("native fixture failed: %v", e)
	}
	t.Log("portable native SDK+OS Queue exercised real pairing lease, staged JSON PUT/GET/DELETE over verified loopback TLS")
}
