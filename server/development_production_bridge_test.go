package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func verifyProdBridge(t *testing.T, prod, dev *sql.DB, source []byte, testSeed []byte, v int) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	execSQL := func(db *sql.DB, q string, args ...any) { _, err := db.Exec(q, args...); must(err) }
	wire := func(x any) *bytes.Reader { p, err := json.Marshal(x); must(err); return bytes.NewReader(p) }
	pub, err := hex.DecodeString(os.Getenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY"))
	must(err)
	// Only the approved project exists in Development at first. The ordinary
	// production-like fixture contains the new artifact's signed metadata.
	const game = "bridgefield"
	v++
	blob := append([]byte(nil), source...)
	clear(blob[76:108])
	copy(blob[76:108], game)
	le.PutUint32(blob[36:], uint32(v))
	pkg, err := inspectDeveloperPackage(game, blob)
	must(err)
	hash := fmt.Sprintf("%x", sha512.Sum512(blob))
	permit, start, end, err := issueTestPermit(testSeed, game, hash, time.Now().Add(-time.Minute))
	must(err)
	for _, db := range []*sql.DB{prod, dev} {
		execSQL(db, "INSERT INTO developer_projects(game,owner_id,title) VALUES($1,1,'Bridge field')", game)
	}
	execSQL(prod, "INSERT INTO developer_builds(project,version,bytes,architectures,sha512,policy,test_permit,test_signed_at,test_expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)", game, v, len(blob), pkg.arches, hash, pkg.policy, permit, start, end)
	schema, err := os.ReadFile("../schema/development_bridge_subjects.sql")
	must(err)
	execSQL(dev, string(schema))
	execSQL(dev, "INSERT INTO development_bridge_projects(game,enabled) VALUES($1,false)", game)

	// Normal existing Arclet ID and Testers endpoints in the authoritative DB.
	owner, testerWeb, device := secret(32), secret(32), secret(32)
	execSQL(prod, "INSERT INTO sessions(digest,account_id,expires) VALUES($1,1,now()+interval '1 hour'),($2,2,now()+interval '1 hour')", digest(owner), digest(testerWeb))
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identity(prod, &hub{db: prod}))
	postID := func(op string, payload request, cookie string, want int) result {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/id/"+op, wire(payload))
		req.Header.Set("Content-Type", "application/json")
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d != %d", op, payload.Action, w.Code, want)
		}
		var o result
		must(json.NewDecoder(w.Body).Decode(&o))
		return o
	}
	slot := 1
	pair := postID("start", request{Device: device, Slot: slot}, "", 200)
	postID("approve", request{Code: pair.Code}, testerWeb, 200)
	token := postID("finish", request{Device: device, Slot: slot, Ticket: pair.Ticket, Nick: "GardenTester"}, "", 200).Token
	var console int64
	must(prod.QueryRow("SELECT number FROM consoles WHERE device=$1", digest(device)).Scan(&console))
	postID("developer", request{Game: game, Action: "invite", Text: "GardenTester"}, owner, 200)
	postID("developer", request{Game: game, Action: "publishTestBuild", Code: hash}, owner, 200)
	job := postID("developer", request{Game: game, Action: "testConsole", Code: hash, Console: console}, testerWeb, 200).Next
	if job < 1 {
		t.Fatal("no real Testers command")
	}
	ch := postID("sync?tests=1&testlease=1", request{Device: device, Slot: slot, Token: token, Action: "home", Pull: true, Games: map[string]int64{}}, "", 200)
	var pulled struct {
		ID               int64
		Hash, TestPermit string
	}
	must(json.Unmarshal(ch.Command, &pulled))
	if pulled.ID != job || pulled.Hash != hash || pulled.TestPermit == "" {
		t.Fatal("normal console sync did not yield signed Testers command")
	}

	// Split Production-like and Development HTTP origins. Internal revalidation
	// requires a mutually authenticated private endpoint and pinned client SPKI.
	prodSrv, devSrv, intSrv := httptest.NewUnstartedServer(nil), httptest.NewUnstartedServer(nil), httptest.NewUnstartedServer(nil)
	origin := func(s *httptest.Server) string { return "https://" + s.Listener.Addr().String() }
	current := time.Now()
	_, delegator, err := ed25519.GenerateKey(rand.Reader)
	must(err)
	pa := prodBridgeAuthority{db: prod, attestation: pub, seal: randBytesForServiceFixture(), alias: randBytesForServiceFixture(), audience: origin(devSrv)}
	pkiPub, pkiKey, err := ed25519.GenerateKey(rand.Reader)
	must(err)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: current.Add(-time.Hour), NotAfter: current.Add(time.Hour), BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign}
	caRaw, err := x509.CreateCertificate(rand.Reader, ca, ca, pkiPub, pkiKey)
	must(err)
	ca, err = x509.ParseCertificate(caRaw)
	must(err)
	peerPub, peerKey, err := ed25519.GenerateKey(rand.Reader)
	must(err)
	peerRaw, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: current.Add(-time.Hour), NotAfter: current.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}, ca, peerPub, pkiKey)
	must(err)
	peer, err := x509.ParseCertificate(peerRaw)
	must(err)
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	intSrv.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool, MinVersion: tls.VersionTLS12}
	issuerMux, currentMux, err := (issuerBoot{
		origin: origin(prodSrv), current: origin(intSrv), audience: origin(devSrv), db: prod,
		attestation: pub, seal: pa.seal, alias: pa.alias, signer: delegator, kid: "Fixture_Bridge",
		clientKey: sha256.Sum256(peer.RawSubjectPublicKeyInfo), keyUntil: current.Add(time.Hour),
	}).handlers()
	must(err)
	var currentDown atomic.Bool
	intSrv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if currentDown.Load() {
			w.WriteHeader(503)
			return
		}
		currentMux.ServeHTTP(w, r)
	})
	intSrv.StartTLS()
	t.Cleanup(intSrv.Close)
	verifiedTransport := intSrv.Client().Transport.(*http.Transport).Clone()
	verifiedTransport.TLSClientConfig.Certificates = []tls.Certificate{{Certificate: [][]byte{peerRaw}, PrivateKey: peerKey}}
	onBehalf := devBridgeAuthority{db: dev, issuer: origin(intSrv), client: &http.Client{Transport: verifiedTransport}, autoMetadata: pub}
	prodSrv.Config.Handler = issuerMux
	cc := devCredentialConfig{
		DB: dev, Issuer: origin(prodSrv), Audience: origin(devSrv), Keys: map[string]devTrustedKey{
			"Fixture_Bridge": {Public: delegator.Public().(ed25519.PublicKey), NotBefore: current.Add(-time.Hour), NotAfter: current.Add(time.Hour)},
		}, Authority: onBehalf, scope: bridgeRegistrationScope(pub),
	}
	devSrv.Config.Handler, err = developmentBridgeMux(t.Context(), cc, bridgeCloudFixtureMount(t, cc))
	must(err)
	prodSrv.StartTLS()
	t.Cleanup(prodSrv.Close)
	devSrv.StartTLS()
	t.Cleanup(devSrv.Close)
	pubkey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(err)
	q := devIssueRequest{devBuildScope: devBuildScope{Game: game, Hash: hash, Version: &v, Slot: &slot, LaunchID: job}, Device: device,
		ProofAlg: devProofP256, ProofKey: hex.EncodeToString(elliptic.Marshal(elliptic.P256(), pubkey.X, pubkey.Y))}
	post := func(s *httptest.Server, op, bearer string, body any, want int) map[string]any {
		t.Helper()
		r, err := http.NewRequest(http.MethodPost, s.URL+"/api/v1/services/"+op, wire(body))
		must(err)
		r.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if s == devSrv && bearer == token {
			t.Fatal("Production device token sent to Development")
		}
		resp, err := s.Client().Do(r)
		must(err)
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("bridge %s: %d != %d", op, resp.StatusCode, want)
		}
		var o map[string]any
		must(json.NewDecoder(resp.Body).Decode(&o))
		return o
	}
	wrong := q
	wrong.LaunchID = 0
	post(prodSrv, "delegate", token, wrong, 401)
	wrong = q
	wrong.ProofAlg = ""
	wrong.ProofKey = strings.Repeat("3", 64)
	post(prodSrv, "delegate", token, wrong, 401)
	raw := post(prodSrv, "delegate", token, q, 200)["delegation"].(string)
	proof := sha256.Sum256([]byte(devProofDomain + raw))
	r, s, err := ecdsa.Sign(rand.Reader, pubkey, proof[:])
	must(err)
	var sig [64]byte
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	cmd := map[string]string{"delegation": raw, "proof": hex.EncodeToString(sig[:])}
	post(devSrv, "exchange", "", cmd, 401)
	var created int
	must(dev.QueryRow("SELECT count(*) FROM development_modules WHERE game=$1", game).Scan(&created))
	if created != 0 {
		t.Fatal("unenrolled project acquired a version")
	}
	execSQL(dev, "UPDATE development_bridge_projects SET enabled=true WHERE game=$1", game)
	// Same game/version may be pre-existing in Dev, but cannot be remapped to
	// a different hash or leave the active registration altered on failure.
	otherHash := strings.Repeat("3", 128)
	execSQL(dev, "INSERT INTO developer_builds(project,version,bytes,architectures,sha512,policy) VALUES($1,$2,$3,$4,$5,$6)",
		game, v, len(blob), pkg.arches, otherHash, pkg.policy)
	execSQL(dev, "INSERT INTO development_modules(game,version,sha512) VALUES($1,$2,$3)", game, v, otherHash)
	post(devSrv, "exchange", "", cmd, 401)
	var occupied string
	must(dev.QueryRow("SELECT sha512 FROM development_modules WHERE game=$1 AND version=$2", game, v).Scan(&occupied))
	if occupied != otherHash {
		t.Fatal("version collision changed registration")
	}
	execSQL(dev, "DELETE FROM development_modules WHERE game=$1 AND version=$2", game, v)
	execSQL(dev, "DELETE FROM developer_builds WHERE project=$1 AND sha512=$2", game, otherHash)
	o := post(devSrv, "exchange", "", cmd, 200)
	post(devSrv, "exchange", "", cmd, 401)
	dv := o["credential"].(string)
	scope := request{Game: game, Version: &v, Slot: slot, ServiceBuild: hash, Device: o["device"].(string)}
	if scope.Device == device {
		t.Fatal("raw Production installation id escaped")
	}
	post(devSrv, "scoped-preflight", dv, scope, 200)
	var localActor int64
	var localEmail sql.NullString
	var localPolicy uint32
	must(dev.QueryRow("SELECT a.id,a.email FROM development_bridge_subjects m JOIN accounts a ON a.id=m.actor_id WHERE m.profile_alias=$1",
		pa.subject("profile", "2")).Scan(&localActor, &localEmail))
	if localActor <= 2 || localEmail.Valid {
		t.Fatal("bridge actor must be unrelated to Production")
	}
	must(dev.QueryRow("SELECT b.policy FROM development_modules d JOIN developer_builds b ON b.project=d.game AND b.sha512=d.sha512 WHERE d.game=$1 AND d.version=$2 AND d.sha512=$3", game, v, hash).Scan(&localPolicy))
	if localPolicy != pkg.policy {
		t.Fatal("bridge did not project immutable approved metadata")
	}

	record := scope
	record.Action = "dataWrite"
	record.Text = "bridge"
	record.Detail = "slot1"
	record.Operation = "abc1"
	post(devSrv, "scoped-lobby", dv, record, 200)
	record.Action = "dataRead"
	record.Operation = ""
	if got := post(devSrv, "scoped-lobby", dv, record, 200)["value"]; got != "abc1" {
		t.Fatal("bridge record did not persist in Development")
	}
	var total int
	must(prod.QueryRow("SELECT count(*) FROM game_records WHERE collection='bridge'").Scan(&total))
	if total != 0 {
		t.Fatal("game writes reached the source DB")
	}
	checkCloud := verifyBridgeCloud(t, devSrv, cc, dv, localActor, scope)
	currentDown.Store(true)
	checkCloud(403)
	currentDown.Store(false)
	checkCloud(200)
	execSQL(dev, "UPDATE development_bridge_projects SET enabled=false WHERE game=$1", game)
	checkCloud(403)
	post(devSrv, "scoped-preflight", dv, scope, 401)
	execSQL(dev, "UPDATE development_bridge_projects SET enabled=true WHERE game=$1", game)
	checkCloud(200)
	postID("developer", request{Game: game, Action: "uninvite", Text: "GardenTester"}, owner, 200)
	post(devSrv, "scoped-preflight", dv, scope, 401)
	post(prodSrv, "delegate", token, q, 401)
	checkCloud(403)
	postID("developer", request{Game: game, Action: "invite", Text: "GardenTester"}, owner, 200)
	checkCloud(403)
	var isolated bool
	must(prod.QueryRow("SELECT to_regnamespace('arclet_cloud_data') IS NULL").Scan(&isolated))
	if !isolated {
		t.Fatal("unexpected Cloud Data schema on the source database")
	}
	t.Log("Cloud Data: mTLS outage, disabled project and Testers removal failed closed; re-inviting did not revive the cancelled launch; no Cloud Data schema on source")
	t.Log("normal Testers bridge: existing pair/start+signed launch, distinct HTTPS/mTLS origins, P-256 PoP, single-use grant, Dev-only write, authoritative revoke, and automatic new version and local actor after one project opt-in")
}
