package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func verifyServiceLaunchProvenance(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); must(e) }
	const game = "multiplayer-canary"
	blob, e := os.ReadFile(os.Getenv("ARCLET_PRIVATE_CANARY_PACKAGE"))
	must(e)
	p, e := inspectDeveloperPackage(game, blob)
	must(e)
	sha := func(b []byte) string { d := sha512.Sum512(b); return hex.EncodeToString(d[:]) }
	localHash := sha(blob)
	// Source and served variants are separate identities. The exact WASM
	// bytes come from the already inspected real public archive fixture.
	baseDigest := sha([]byte("fixture original reviewed upload"))
	variantDigest := sha([]byte("fixture signed board-specific package"))
	now := time.Now()
	seed := randBytesForServiceFixture()
	signer := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	permit, begin, end, e := issueTestPermit(seed, game, localHash, now.Add(-time.Minute))
	must(e)
	exec("INSERT INTO developer_projects(game,owner_id,title) VALUES($1,1,'Canary')", game)
	private, e := compileUploadServiceBuilds(game, localHash, p, blob)
	must(e)
	exec(`INSERT INTO developer_builds(project,sha512,version,bytes,architectures,policy,compatibility,package_inspection,test_permit,test_signed_at,test_expires_at)
 VALUES($1,$2,$3,$4,$5,$6,'{}','{}',$7,$8,$9)`, game, localHash, p.version, len(blob), p.arches, p.policy, permit, begin, end)
	for i := 0; i < 2; i++ {
		tx, e := db.BeginTx(ctx, nil)
		must(e)
		for _, build := range private {
			must(recordServiceBuild(ctx, tx, build))
		}
		must(tx.Commit())
	}
	var privateCount int
	must(db.QueryRow("SELECT count(*) FROM service_builds WHERE game=$1 AND build_sha512=$2", game, localHash).Scan(&privateCount))
	if privateCount != 2 {
		t.Fatalf("new upload did not register exactly two private lanes: %d", privateCount)
	}
	exec("UPDATE developer_builds SET test_shared=true WHERE project=$1 AND sha512=$2", game, localHash)
	exec("INSERT INTO developer_testers(project,account_id) VALUES($1,2)", game)
	ownerDevice, testerDevice := secret(32), secret(32)
	ownerSession, testerSession := secret(32), secret(32)
	exec("INSERT INTO consoles(device,owner_id) VALUES($1,1),($2,2)", digest(ownerDevice), digest(testerDevice))
	exec("INSERT INTO profile_links(device,slot,account_id) VALUES($1,0,1),($2,0,2)", digest(ownerDevice), digest(testerDevice))
	exec(`INSERT INTO sessions(digest,account_id,device,slot,expires)
 VALUES($1,1,$2,0,now()+interval '1 hour'),($3,2,$4,0,now()+interval '1 hour')`,
		digest(ownerSession), digest(ownerDevice), digest(testerSession), digest(testerDevice))
	var job int64
	must(db.QueryRow(`INSERT INTO commands(device,requester,game,operation,state,expires,build_hash)
 VALUES($1,2,$2,'test','running',now()+interval '10 minutes',$3) RETURNING id`, digest(testerDevice), game, localHash).Scan(&job))
	f := newSignedCatalogFixture(t, 0, 0)
	pub := f.root
	revision := strings.Repeat("c", 64)
	prefix := "v1/" + revision
	version := fmt.Sprintf("%d.%d.%d", p.version>>16, p.version>>8&255, p.version&255)
	detail := catalogGame{ID: game, Version: version, Server: 1, SourceDigest: baseDigest, ReviewID: 1,
		Sessions: &sessionPolicy{Max: int(p.policy >> 8 & 255), Create: p.policy&1 != 0, Relay: p.policy&2 != 0, WASM: true}}
	served := storeSite + "games/" + game + "-" + version
	detail.Targets = map[string]signedCatalogPackage{
		"esp32":   {URL: served + ".esp32.arc", SHA512: localHash, Build: localHash, Size: int64(len(blob))},
		"esp32s3": {URL: served + ".esp32s3.arc", SHA512: variantDigest, Build: variantDigest, Size: int64(len(blob))}}
	jsonDoc := func(v any) []byte { t.Helper(); x, e := json.Marshal(v); must(e); return x }
	files := map[string][]byte{
		"v1/index.json": jsonDoc(map[string]any{"format": 1, "revision": revision, "date": "2026-12-20", "schema": signedCatalogSchema, "pages": 1, "total": 1}),
		prefix + "/pages/1.json": jsonDoc(map[string]any{"format": 1, "revision": revision, "page": 1,
			"games": []map[string]any{{"id": game, "version": version, "targets": map[string]any{"esp32": map[string]int{"size": len(blob)}, "esp32s3": map[string]int{"size": len(blob)}}, "sessions": true, "server": 1}}}),
		prefix + "/games/" + game + ".json":            jsonDoc(map[string]any{"format": 1, "revision": revision, "game": detail}),
		"games/" + game + "-" + version + ".esp32.arc": blob,
	}
	signedFetch := func(_ context.Context, path string, n int) ([]byte, error) {
		isSig := strings.HasSuffix(path, ".sig")
		raw, ok := files[strings.TrimSuffix(path, ".sig")]
		if !ok {
			return nil, errStoreNotFound
		}
		if isSig {
			return f.certificate(raw), nil
		}
		if len(raw) > n {
			return nil, errConflict
		}
		return raw, nil
	}
	privateRead := func(_ context.Context, g, d string) ([]byte, error) {
		if g != game || d != localHash {
			return nil, errDenied
		}
		return blob, nil
	}
	must(syncModules(ctx, db, pub, signedFetch))
	must(syncModules(ctx, db, pub, signedFetch))
	dev := serviceBuildKey{game, realmDevelopment, localHash, p.version}
	test := serviceBuildKey{game, realmTesters, localHash, p.version}
	store := serviceBuildKey{game, realmProduction, baseDigest, p.version}
	must(activatePrivateServiceBuild(ctx, db, 1, dev, nil, privateRead))
	if e = activatePrivateServiceBuild(ctx, db, 1, test, nil, privateRead); !errors.Is(e, errDenied) {
		t.Fatalf("unpinned Testers permit accepted: %v", e)
	}
	must(activatePrivateServiceBuild(ctx, db, 1, test, signer, privateRead))
	for _, k := range []serviceBuildKey{dev, test, store} {
		build, e := loadServiceBuild(ctx, db, k)
		must(e)
		if len(build.WASM) == 0 || build.Key != k {
			t.Fatalf("missing verified WASM payload for %s", k.Environment)
		}
	}
	var count int
	must(db.QueryRow("SELECT count(*) FROM service_builds WHERE game=$1 AND version=$2", game, p.version).Scan(&count))
	if count != 3 {
		t.Fatalf("one packed version failed to keep three registrations: %d", count)
	}
	for _, k := range []serviceBuildKey{dev, test, store} {
		var raw []byte
		must(db.QueryRow(serviceLaneReleaseRowsSQL, game, 1, k.Environment).Scan(&raw))
		var builds []struct {
			Hash  string `json:"build_sha512"`
			Stage string `json:"stage"`
			Ready bool   `json:"registered"`
		}
		must(json.Unmarshal(raw, &builds))
		if len(builds) != 1 || builds[0].Hash != k.SHA512 || builds[0].Stage != k.Environment || !builds[0].Ready {
			t.Fatalf("console realm %s leaked or hid exact build: %s", k.Environment, raw)
		}
		must(db.QueryRow(serviceLaneReleaseRowsSQL, game, 2, k.Environment).Scan(&raw))
		if string(raw) != "[]" {
			t.Fatalf("non-owner saw service inventory for %s", k.Environment)
		}
	}

	slot := 0
	base := serviceLaunchRequest{devBuildScope: devBuildScope{Game: game, Version: &p.version, Slot: &slot, Hash: localHash},
		Token: ownerSession, Device: ownerDevice, Action: "instanceJoin", Text: "sector", Detail: "-128/-128"}
	var proved serviceLaunch
	mux := http.NewServeMux()
	mux.Handle("POST "+gameServicesPath, gameServicesHTTP(db, signer, func(ctx context.Context, l serviceLaunch, in request) (result, error) {
		if in.Token != "" || in.Environment != "" || in.ServiceBuild != "" || in.Game != game || in.Action != "instanceJoin" {
			t.Fatalf("unverified client metadata reached worker dispatch: %+v", in)
		}
		tx, e := db.BeginTx(ctx, nil)
		if e != nil {
			return result{}, e
		}
		defer tx.Rollback()
		_, e = l.recheck(ctx, tx)
		if e != nil {
			return result{}, e
		}
		if e = tx.Commit(); e != nil {
			return result{}, e
		}
		proved = l
		return result{Environment: l.Build.Environment, ServiceBuild: l.Build.SHA512}, nil
	}))
	call := func(in any, expect int) []byte {
		t.Helper()
		proved = serviceLaunch{}
		r := httptest.NewRequest(http.MethodPost, gameServicesPath, bytes.NewReader(jsonDoc(in)))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != expect {
			t.Fatalf("response %d want %d: %s", w.Code, expect, w.Body)
		}
		return w.Body.Bytes()
	}
	call(base, 200)
	if proved.Build != store {
		t.Fatal("signed served hash did not resolve Store source")
	}
	variant := base
	variant.Hash = variantDigest
	call(variant, 200)
	if proved.Build != store {
		t.Fatal("signed hardware alias did not resolve same release")
	}
	source := base
	source.Hash = baseDigest
	call(source, 403)
	prodUnknown := base
	prodUnknown.Hash = strings.Repeat("a", 128)
	call(prodUnknown, 403)
	devel := base
	devel.Developer = true
	call(devel, 200)
	if proved.Build != dev {
		t.Fatal("owner's exact registration didn't resolve Development")
	}
	notOwner := devel
	notOwner.Device = testerDevice
	notOwner.Token = testerSession
	call(notOwner, 403)
	tester := base
	tester.Device = testerDevice
	tester.Token = testerSession
	tester.LaunchID = job
	call(tester, 200)
	validTest := proved
	if validTest.Build != test || validTest.AccountID != 2 || validTest.Job != job || !validTest.Until.Before(now.Add(11*time.Minute)) {
		t.Fatalf("Testers didn't use the active signed launch")
	}
	t.Run("scoped-runtime-real-worker", func(t *testing.T) { verifyScopedRuntimeConsumer(t, db, signer, base, devel, tester) })
	t.Run("matchmaking-exact-lanes", func(t *testing.T) { verifyScopedQueueLanes(t, db, signer, base, devel, tester, store, dev, test) })

	t.Run("one-worker-console-lanes", func(t *testing.T) {
		t.Setenv("ARCLET_ENV", realmProduction)
		t.Setenv("MATCH_HOST", "127.0.0.1")
		for _, k := range []serviceBuildKey{dev, test, store} {
			tx, err := db.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
			must(err)
			g := gameUsage{Game: game, Realm: k.Environment}
			must(loadScopedServices(t.Context(), tx, &g, monthStart(time.Now()).Format("2006-01"), 1))
			must(tx.Rollback())
			matched := fmt.Sprintf(`"build_sha512":"%s"`, k.SHA512)
			if g.Services.Scope.Matchmaking != scopeAvailable || g.Services.Scope.Runtime != scopeAvailable ||
				!bytes.Contains(g.Services.Releases, []byte(matched)) || !bytes.Contains(g.Services.Queues, []byte(matched)) {
				t.Fatalf("single-worker Console could not read %s scope: %+v", k.Environment, g.Services)
			}
			if k.Environment == realmTesters && (g.Services.TestAchievementBuilds == nil ||
				len(*g.Services.TestAchievementBuilds) == 0) {
				t.Fatal("Testers achievement builds disappeared")
			}
		}
	})

	// Verify the actual bounded transport continuation. This lease remains
	// entirely in one hub; no reusable token or platform entitlement is exposed.
	var leases, restarted serviceRunLeases
	stamp := time.Now()
	lease, err := leases.grant(validTest, stamp)
	must(err)
	again, err := leases.grant(validTest, stamp)
	must(err)
	freshID, err := restarted.grant(validTest, stamp)
	must(err)
	if !equal(lease, again) || equal(lease, freshID) || restarted.active(lease, 2, test, stamp) ||
		!leases.active(lease, 2, test, stamp.Add(time.Second)) || leases.active(lease, 2, test, stamp.Add(serviceRunWindow)) ||
		leases.active(lease, 2, dev, stamp) || leases.active(lease, 2, store, stamp) || leases.active(lease, 1, test, stamp) ||
		validTest.input.Token != "" || validTest.input.Device != "" {
		t.Fatal("opaque lease lost build, account, time or boot isolation")
	}

	badJob := tester
	badJob.LaunchID++
	call(badJob, 403) // actual SHA-512 is also a signed Store alias: never fall back
	badDevice := tester
	badDevice.Device = ownerDevice
	call(badDevice, 403)
	badLane := tester
	badLane.Developer = true
	call(badLane, 400)
	forgedSelector := map[string]any{}
	must(json.Unmarshal(jsonDoc(base), &forgedSelector))
	forgedSelector["environment"] = "testers"
	call(forgedSelector, 400)
	exec("DELETE FROM developer_testers WHERE project=$1 AND account_id=2", game)
	call(tester, 403)
	tx, e := db.BeginTx(ctx, nil)
	must(e)
	if _, e = leases.verify(ctx, tx, lease, 2, test, stamp); e == nil {
		t.Fatal("revoked job reused verified launch")
	}
	must(tx.Rollback())
	exec("INSERT INTO developer_testers(project,account_id) VALUES($1,2)", game)
	exec("UPDATE commands SET expires=now()-interval '1 second' WHERE id=$1", job)
	call(tester, 403)
	exec("UPDATE commands SET expires=now()+interval '1 minute' WHERE id=$1", job)
	badPermit := append([]byte(nil), permit...)
	badPermit[len(badPermit)-1] ^= 1
	exec("UPDATE developer_builds SET test_permit=$1 WHERE project=$2 AND sha512=$3", badPermit, game, localHash)
	call(tester, 403)
	call(devel, 200) // Testers permit does not change owner Development access
	exec("UPDATE developer_builds SET test_permit=$1 WHERE project=$2 AND sha512=$3", permit, game, localHash)
	older, start, finish, e := issueTestPermit(seed, game, localHash, now.Add(-29*24*time.Hour))
	must(e)
	exec("UPDATE developer_builds SET test_permit=$1,test_signed_at=$2,test_expires_at=$3 WHERE project=$4 AND sha512=$5",
		older, start, finish, game, localHash)
	call(tester, 403)
	call(base, 200)
}
