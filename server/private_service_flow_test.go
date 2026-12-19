package main

// Opt-in local integration fixture. No Arclet server, credentials, or remote
// DSN. Requires Go 1.25, cached dependencies, initdb and pg_ctl on PATH.
// ARCLET_ISOLATED_SERVICES=1 go test -count=1 -run '^TestPrivateServiceFlow$' -v ./server
import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPrivateServiceFlow(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_SERVICES") != "1" {
		t.Skip("requires disposable local PostgreSQL")
	}
	for _, v := range os.Environ() {
		if key, _, _ := strings.Cut(v, "="); strings.HasPrefix(key, "PG") || strings.HasPrefix(key, "DEVELOPER_") || key == "ARCLET_TEST_SIGNING_SEED" {
			t.Setenv(key, "")
		}
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pw := secret(32)
	pwFile := filepath.Join(t.TempDir(), "pg-pass")
	if err := os.WriteFile(pwFile, []byte(pw+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pg := func(bin string, args ...string) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", bin, err, b)
		}
	}
	pg("initdb", "-D", dir, "--no-locale", "-E", "UTF8", "-A", "scram-sha-256", "--pwfile="+pwFile, "-U", "arclet_dev_fixture")
	pg("pg_ctl", "-D", dir, "-l", filepath.Join(dir, "pg.log"), "-o", "-h 127.0.0.1 -p 58478 -k ''", "-w", "start")
	defer pg("pg_ctl", "-D", dir, "-w", "-m", "fast", "stop")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	open := func(name string) *sql.DB {
		t.Helper()
		db, err := sql.Open("postgres", "host=127.0.0.1 port=58478 user=arclet_dev_fixture sslmode=disable password="+pw+" dbname="+name)
		must(err)
		var actual string
		must(db.QueryRow("SHOW data_directory").Scan(&actual))
		if actual != dir {
			t.Fatal("not our disposable PG cluster")
		}
		return db
	}
	admin := open("postgres")
	defer admin.Close()
	sqlRun := func(db *sql.DB, q string, args ...any) { t.Helper(); _, err := db.Exec(q, args...); must(err) }
	fresh := func(name string) *sql.DB {
		t.Helper()
		sqlRun(admin, "CREATE DATABASE "+name)
		db := open(name)
		files, err := filepath.Glob("../migrations/*.sql")
		must(err)
		if len(files) == 0 {
			t.Fatal("No migrations")
		}
		for _, f := range files {
			b, err := os.ReadFile(f)
			must(err)
			sqlRun(db, string(b))
		}
		sqlRun(db, "INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES ('GardenAuthor','a','b','c'),('GardenTester','d','e','f')")
		sqlRun(db, "INSERT INTO developer_projects(game,owner_id,title) VALUES('garden',1,'Garden')")
		return db
	}
	t.Run("checkpoint-table-removal", func(t *testing.T) {
		sqlRun(admin, "CREATE DATABASE arclet")
		defer sqlRun(admin, "DROP DATABASE arclet")
		db := open("arclet")
		defer db.Close()
		verifyCheckpointMigration(t, db)
	})
	t.Run("runtime-instances", func(t *testing.T) {
		db := fresh("arclet_runtime_instances")
		defer db.Close()
		verifyRuntimeInstances(t, db)
	})
	t.Run("service-launch-provenance", func(t *testing.T) {
		if os.Getenv("ARCLET_PRIVATE_CANARY_PACKAGE") == "" {
			t.Skip("set ARCLET_PRIVATE_CANARY_PACKAGE to the CI multiplayer-canary.arc")
		}
		db := fresh("arclet_service_launches")
		defer db.Close()
		verifyServiceLaunchProvenance(t, db)
	})

	t.Run("queue-signed-policy", func(t *testing.T) {
		db := fresh("arclet_queue_signed_policy")
		defer db.Close()
		verifySignedQueuePolicy(t, db)
	})
	t.Run("services-realms", func(t *testing.T) {
		db := fresh("arclet_services_realms")
		defer db.Close()
		verifyServicesRealms(t, db)
	})
	t.Run("queue-analytics", func(t *testing.T) {
		db := fresh("arclet_queue_analytics")
		defer db.Close()
		verifyQueueAnalytics(t, db)
	})
	t.Run("automatic-queue", func(t *testing.T) {
		db := fresh("arclet_automatic_queue")
		defer db.Close()
		verifyAutoMatchmaking(t, db, "relay")
	})
	t.Run("automatic-queue-wasm", func(t *testing.T) {
		db := fresh("arclet_queue_wasm")
		defer db.Close()
		verifyAutoMatchmaking(t, db, "wasm")
	})
	t.Run("sessions-only-matchmaking", func(t *testing.T) {
		db := fresh("arclet_sessions_only")
		defer db.Close()
		verifySessionOnlyMatchmaking(t, db)
	})

	t.Run("private-multiplayer-canary", func(t *testing.T) {
		if os.Getenv("ARCLET_PRIVATE_CANARY_PACKAGE") == "" {
			t.Skip("set ARCLET_PRIVATE_CANARY_PACKAGE to the CI multiplayer-canary.arc")
		}
		db := fresh("arclet_private_multiplayer_canary")
		defer db.Close()
		verifyPrivateMultiplayerCanary(t, db)
	})

	t.Run("isolated-runtime-inventory", func(t *testing.T) {
		db := fresh("arclet_development")
		defer sqlRun(admin, "DROP DATABASE arclet_development")
		defer db.Close()
		verifyIsolatedRuntimeInventory(t, db)
	})
	dev := fresh("arclet_development")
	defer dev.Close()
	control := fresh("arclet_testers_lab")
	defer control.Close()
	if !issuerDatabaseReady(context.Background(), control, testersLabIssuerMode) ||
		issuerDatabaseReady(context.Background(), control, "production") ||
		issuerDatabaseReady(context.Background(), dev, testersLabIssuerMode) {
		t.Fatal("configured issuer modes must not share or point to the wrong database")
	}
	const game = "garden"
	v := 0x010203
	sqlRun(control, "INSERT INTO session_policy VALUES('garden',$1,4,true,true,false,false)", v)
	sqlRun(dev, "INSERT INTO game_records(game,owner_id,collection,key,value,public) VALUES('garden',2,'inventory','slot1',decode('dd','hex'),true)")
	sqlRun(control, "INSERT INTO game_records(game,owner_id,collection,key,value,public) VALUES('garden',2,'inventory','slot1',decode('ee','hex'),false)")
	// Structurally valid relay metadata only. Never executed, shared online or
	// treated as a release. The artifact fetch function reads a local byte slice.
	blob := make([]byte, 320)
	copy(blob, "ACL0")
	le.PutUint16(blob[6:], 28)
	le.PutUint32(blob[8:], 28)
	le.PutUint32(blob[12:], 256)
	le.PutUint32(blob[16:], 284)
	le.PutUint32(blob[20:], 1)
	le.PutUint32(blob[24:], 0x53010403)
	copy(blob[28:], "ARCM")
	le.PutUint16(blob[34:], 256)
	le.PutUint32(blob[36:], uint32(v))
	le.PutUint32(blob[52:], 256)
	copy(blob[76:], game)
	blob[284] = 1
	le.PutUint32(blob[292:], 316)
	le.PutUint32(blob[296:], 4)
	pkg, err := inspectDeveloperPackage(game, blob)
	must(err)
	hash := fmt.Sprintf("%x", sha512.Sum512(blob))
	seed := randBytesForServiceFixture()
	publicKey := hex.EncodeToString(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
	t.Setenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY", publicKey)
	permit, start, end, err := issueTestPermit(seed, game, hash, time.Now().Add(-time.Minute))
	must(err)
	sqlRun(dev, "INSERT INTO developer_builds(project,version,bytes,architectures,sha512,policy,test_permit,test_signed_at,test_expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)", game, pkg.version, len(blob), pkg.arches, hash, pkg.policy, permit, start, end)
	ownerToken, device, token := secret(32), secret(32), secret(32)
	sqlRun(dev, "INSERT INTO sessions(digest,account_id,expires) VALUES($1,1,now()+interval '1 hour')", digest(ownerToken))
	sqlRun(dev, "INSERT INTO consoles(device,owner_id) VALUES($1,2)", digest(device))
	sqlRun(dev, "INSERT INTO profile_links(device,slot,account_id) VALUES($1,0,2)", digest(device))
	sqlRun(dev, "INSERT INTO sessions(digest,account_id,device,slot,expires) VALUES($1,2,$2,0,now()+interval '1 hour')", digest(token), digest(device))
	t.Setenv("ARCLET_ENV", "development")
	h := &hub{db: dev}
	mux := http.NewServeMux()
	id := identity(dev, h)
	mux.Handle("POST /api/v1/id/{op}", id)
	mux.Handle("POST /api/v1/services/{service}", id)
	post := func(op string, q request, want int) result {
		t.Helper()
		b, err := json.Marshal(q)
		must(err)
		prefix := "/api/v1/id/"
		if strings.HasPrefix(op, "services/") {
			prefix = "/api/v1/"
		}
		r := httptest.NewRequest(http.MethodPost, prefix+op, bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		if q.Device == "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: ownerToken})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d", op, q.Action, w.Code, want)
		}
		var out result
		must(json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	out := post("developer", request{Action: "invite", Game: game, Text: "GardenTester"}, 200)
	if out.Environment != "development" {
		t.Fatal("owner origin is not Development")
	}
	post("developer", request{Action: "publishTestBuild", Game: game, Code: hash}, 200)
	data := request{Game: game, Version: &v, Device: device, Token: token, Text: "inventory", Detail: "slot1", Action: "dataWrite", Operation: "0102"}
	post("lobby", data, 401)
	pre := request{Game: game, Version: &v, Device: device, Token: token, ServiceBuild: hash}
	post("services/preflight", pre, 401)
	t.Log("group sharing alone did not register the service")
	ctx := context.Background()
	fetch := func(_ context.Context, id, code string) ([]byte, error) {
		if id != game || code != hash {
			t.Fatal("wrong package requested")
		}
		return blob, nil
	}
	reg := request{Action: "activateTest", Game: game, Code: hash}
	t.Setenv("ARCLET_ENV", "production")
	noReg, err := control.Begin()
	must(err)
	blocked := activateTest(ctx, noReg, 1, reg, fetch)
	must(noReg.Rollback())
	if blocked != errDenied {
		t.Fatal("private activation must be rejected in control's production mode")
	}
	t.Setenv("ARCLET_ENV", "development")
	t.Log("production-mode control rejected private activation")
	tx, err := dev.Begin()
	must(err)
	defer tx.Rollback()
	must(activateTest(ctx, tx, 1, reg, fetch))
	must(tx.Commit())
	var registered string
	must(dev.QueryRow("SELECT sha512 FROM development_modules WHERE game=$1 AND version=$2", game, v).Scan(&registered))
	if registered != hash {
		t.Fatal("wrong activated build")
	}
	t.Setenv("ARCLET_ENV", "production")
	post("services/preflight", pre, 401)
	t.Setenv("ARCLET_ENV", "development")
	t.Setenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY", "")
	post("services/preflight", pre, 401)
	t.Setenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY", publicKey)
	mismatch := pre
	mismatch.ServiceBuild = strings.Repeat("3", 128)
	post("services/preflight", mismatch, 401)
	scope := post("services/preflight", pre, 200)
	if scope.Environment != "development" || scope.ServiceBuild != hash || scope.Token != "" || scope.Nick != "" {
		t.Fatal("bad preflight response")
	}
	data.ServiceBuild = hash
	post("lobby", data, 400)
	noBackup := data
	noBackup.Action = "cloudHead"
	post("services/lobby", noBackup, 401)
	t.Log("service preflight bound to development and exact signed package; missing key, scopes and OS backups refused")
	for _, action := range []string{"dataRead", "dataWrite", "dataList", "dataDelete"} {
		data.Action = action
		post("services/lobby", data, 401)
		bare := data
		bare.ServiceBuild = ""
		post("lobby", bare, 401)
	}
	// Old public row survives intact but cannot be used or counted in Services.
	var old string
	must(dev.QueryRow("SELECT encode(value,'hex') FROM game_records WHERE game='garden' AND owner_id=2 AND collection='inventory' AND key='slot1'").Scan(&old))
	if old != "dd" {
		t.Fatal("retained record changed")
	}
	status := post("usage", request{Game: game}, 200)
	if len(status.Usage) != 1 {
		t.Fatal("missing Services usage")
	}
	g := status.Usage[0]
	if g.Environment != "Development" || g.Stored != 0 || g.Writes != 0 || g.Reads != 0 {
		t.Fatalf("retired record counted: %q, %d writes %d reads %d stored", g.Environment, g.Writes, g.Reads, g.Stored)
	}
	raw, err := json.Marshal(g.Services)
	must(err)
	if bytes.Contains(raw, []byte("inventory")) || bytes.Contains(raw, []byte("maxRecords")) {
		t.Fatal("retired Records meter")
	}
	var metrics struct{ Versions []struct{ Version int } }
	must(json.Unmarshal(raw, &metrics))
	if len(metrics.Versions) != 1 || metrics.Versions[0].Version != v {
		t.Fatal("registration version missing")
	}
	t.Log("public Records operations denied in Dev; original row retained and excluded from live usage")
	checkPaired, issuePaired := verifyPairedDevCredentials(t, control, dev, game, hash, v)
	checkPaired(200)
	checkSQL := verifySQLDevAuthority(t, dev, control, game, hash, v)
	verifyProdBridge(t, control, dev, blob, seed, v)
	t.Run("bridge-registered-multiplayer", func(t *testing.T) {
		verifyBridgeRegisteredMultiplayer(t, dev)
	})

	post("developer", request{Action: "uninvite", Game: game, Text: "GardenTester"}, 200)
	checkPaired(401)
	checkSQL(401)
	issuePaired(401)
	post("services/lobby", data, 401)
	post("services/preflight", pre, 401)
	post("developer", request{Action: "invite", Game: game, Text: "GardenTester"}, 200)
	expired, a, b, err := issueTestPermit(seed, game, hash, time.Now().Add(-29*24*time.Hour))
	must(err)
	sqlRun(dev, "UPDATE developer_builds SET test_permit=$1,test_signed_at=$2,test_expires_at=$3 WHERE project=$4", expired, a, b, game)
	checkPaired(401)
	checkSQL(401)
	issuePaired(401)
	post("services/preflight", pre, 401)
	post("services/lobby", data, 401)
	var before string
	must(control.QueryRow("SELECT encode(value,'hex') FROM game_records WHERE game='garden' AND owner_id=2 AND collection='inventory' AND key='slot1'").Scan(&before))
	if before != "ee" {
		t.Fatal("control changed")
	}
	for _, db := range []*sql.DB{dev, control} {
		var rows int
		must(db.QueryRow("SELECT (SELECT count(*) FROM cloud_saves)+(SELECT count(*) FROM achievements)").Scan(&rows))
		if rows != 0 {
			t.Fatal("unexpected backup/achievement")
		}
	}
	verifyRetiredGameRecordsAndRuntime(t, control, game, v)
	t.Log("revocation stopped access; same game/version/key in separate local control database unchanged; no backup or achievement records created")
	primary := fresh("arclet")
	defer primary.Close()
	t.Run("single-production-origin-canary", func(t *testing.T) { verifyProductionCanaryFixture(t, primary, control, blob, seed) })
	t.Run("single-primary-database", func(t *testing.T) { verifyPrimaryGameCloud(t, primary) })
	uploadLab := fresh("arclet_upload_lab")
	defer uploadLab.Close()
	t.Run("latest-only-upload-and-review", func(t *testing.T) {
		t.Setenv("ARCLET_LISTING_TEST_DSN", "host=127.0.0.1 port=58478 user=arclet_dev_fixture sslmode=disable password="+pw+" dbname=arclet_upload_lab")
		TestDeveloperBuildUploadCompatibility(t)
	})

}
func randBytesForServiceFixture() []byte {
	b := make([]byte, 32)
	_, err := rand.Read(b)
	if err != nil {
		panic(err)
	}
	return b
}
