package main

// Candidate only: one exact native diagnostic, not a game API. No default mount.
import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"time"

	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

const productionDatabaseCanaryPath = "/api/v1/services/database-canary"
const productionCanaryLifetime = time.Hour

type productionCanary struct {
	db     *sql.DB
	signer ed25519.PublicKey
	origin devOrigin
	proxy  netip.Addr
	busy   chan struct{}
}

type canaryRequest struct {
	session []byte // digest of existing first-party device token; never sent to any other service
	launch  int64
	slot    int
	build   string
}

type canarySQL interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Explicit constructor input and exact Production DB name; no env/transport changes
// are made by this handler. Backend direct TLS is preferred. A proxy IP is optional
// and valid only when the operator protects the origin and overwrites XFP at ingress.
func newProductionDatabaseCanary(ctx context.Context, db *sql.DB, enabled bool, signer ed25519.PublicKey, proxy netip.Addr) (http.Handler, error) {
	if !enabled {
		return nil, nil
	}
	if len(signer) != ed25519.PublicKeySize || !issuerDatabaseReady(ctx, db, "production") ||
		(proxy.IsValid() && !proxy.IsPrivate() && !proxy.IsLoopback()) {
		return nil, errors.New("Cloud Data production canary credential, origin or database invalid")
	}
	var ready bool
	err := db.QueryRowContext(ctx, `SELECT to_regclass('arclet_cloud_data.production_native_probe') IS NOT NULL
		AND to_regclass('arclet_cloud_data.cd_collections') IS NOT NULL
		AND to_regclass('arclet_cloud_data.cd_objects') IS NOT NULL`).Scan(&ready)
	if err != nil || !ready {
		return nil, errors.New("Cloud Data production canary schema missing; operator review required")
	}
	return &productionCanary{db: db, signer: append(ed25519.PublicKey(nil), signer...), origin: parseDevOrigin(arcletProductionOrigin),
		proxy: proxy.Unmap(), busy: make(chan struct{}, 2)}, nil
}

func configuredProductionDatabaseCanary(ctx context.Context, db *sql.DB) (http.Handler, error) {
	if os.Getenv("ARCLET_ENABLE_PRODUCTION_DATABASE_CANARY") != "1" {
		return nil, nil
	}
	if os.Getenv("ARCLET_ENV") != "production" {
		return nil, errors.New("canary requires explicit ARCLET_ENV=production")
	}
	signer, err := fixedKey("ARCLET_PRODUCTION_CANARY_TEST_PUBLIC_KEY")
	if err != nil {
		return nil, errors.New("invalid canary AT28 public key")
	}
	var proxy netip.Addr
	if raw := os.Getenv("ARCLET_PRODUCTION_CANARY_PROXY_IP"); raw != "" {
		proxy, err = netip.ParseAddr(raw)
		if err != nil || proxy.Zone() != "" {
			return nil, errors.New("invalid canary proxy peer IP")
		}
	}
	return newProductionDatabaseCanary(ctx, db, true, ed25519.PublicKey(signer), proxy)
}

func singleCanaryHeader(r *http.Request, name string) string {
	x := r.Header.Values(name)
	if len(x) != 1 {
		return ""
	}
	return x[0]
}

func (c *productionCanary) input(w http.ResponseWriter, r *http.Request) (canaryRequest, []byte, bool) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Host != c.origin.host || r.URL.EscapedPath() != productionDatabaseCanaryPath || r.URL.RawQuery != "" ||
		r.URL.ForceQuery || r.Header.Get("Cookie") != "" || r.Header.Get("Sec-Fetch-Site") == "cross-site" ||
		r.Header.Get("Origin") != "" || r.Header.Get("Content-Encoding") != "" || len(r.TransferEncoding) != 0 ||
		(r.Method != http.MethodGet && r.Method != http.MethodPut) {
		return canaryRequest{}, nil, false
	}
	if r.TLS == nil {
		machine, _, err := net.SplitHostPort(r.RemoteAddr)
		peer, err2 := netip.ParseAddr(machine)
		if !c.proxy.IsValid() || err != nil || err2 != nil || peer.Unmap() != c.proxy ||
			singleCanaryHeader(r, "X-Forwarded-Proto") != "https" {
			return canaryRequest{}, nil, false
		}
	}
	auth := singleCanaryHeader(r, "Authorization")
	if len(auth) != 71 || auth[:7] != "Bearer " || !keyRE.MatchString(auth[7:]) {
		return canaryRequest{}, nil, false
	}
	launchRaw := singleCanaryHeader(r, "Arclet-Canary-Launch")
	launch, e1 := strconv.ParseInt(launchRaw, 10, 64)
	slotRaw := singleCanaryHeader(r, "Arclet-Canary-Slot")
	slot, e2 := strconv.Atoi(slotRaw)
	build := singleCanaryHeader(r, "Arclet-Canary-Build-SHA512")
	if e1 != nil || launch < 1 || strconv.FormatInt(launch, 10) != launchRaw || e2 != nil ||
		slot < 0 || slot > 3 || strconv.Itoa(slot) != slotRaw || !buildHash.MatchString(build) {
		return canaryRequest{}, nil, false
	}
	q := canaryRequest{session: digest(auth[7:]), launch: launch, slot: slot, build: build}
	if r.Method == http.MethodGet {
		return q, nil, r.ContentLength == 0 && r.Header.Get("Content-Type") == "" &&
			r.Header.Get("Arclet-Schema") == "" && r.Header.Get("Arclet-Revision") == ""
	}
	if r.ContentLength < 1 || r.ContentLength > 256 || singleCanaryHeader(r, "Content-Type") != "application/json" ||
		singleCanaryHeader(r, "Arclet-Schema") != "1" || singleCanaryHeader(r, "Arclet-Revision") != "0" {
		return canaryRequest{}, nil, false
	}
	got, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256))
	expected := []byte(`{"source":"arclet-prod-device","launch":"` + launchRaw + `"}`)
	if err != nil || !bytes.Equal(got, expected) {
		return canaryRequest{}, nil, false
	}
	return q, got, true
}

func (c *productionCanary) current(ctx context.Context, conn canarySQL, q canaryRequest, lock bool) (clouddata.Scope, error) {
	var a clouddata.Scope
	var permit, device []byte
	var start, end time.Time
	lockJoin, lockTester := "", ""
	if lock {
		lockJoin = " FOR SHARE OF g,s,l,c,k,p,b"
		lockTester = " FOR SHARE OF t"
	}
	err := conn.QueryRowContext(ctx, `SELECT s.account_id,s.device,b.version,b.test_permit,b.test_signed_at,b.test_expires_at,
	 least(s.expires,k.expires,b.test_expires_at,g.expires)
 FROM arclet_cloud_data.production_native_probe g
 JOIN sessions s ON s.account_id=g.account_id
 JOIN profile_links l ON l.device=s.device AND l.slot=s.slot AND l.account_id=s.account_id
 JOIN consoles c ON c.device=s.device AND c.owner_id=s.account_id
 JOIN commands k ON k.device=s.device AND k.requester=s.account_id AND k.game=g.game AND k.build_hash=g.sha512
 JOIN developer_projects p ON p.game=g.game
 JOIN developer_builds b ON b.project=g.game AND b.sha512=g.sha512 AND b.version=g.version
 JOIN arclet_cloud_data.cd_collections coll ON coll.environment='production' AND coll.game=g.game AND coll.name='diagnostics'
   AND coll.kind='database' AND coll.schema_version=1 AND coll.read_acl='owner' AND coll.write_acl='owner'
   AND coll.owner_limit<=4 AND coll.item_limit<=4 AND coll.byte_limit<=2048
 WHERE g.singleton AND g.enabled AND g.expires>statement_timestamp()
 AND g.expires<=statement_timestamp()+interval '1 hour' AND g.game=$1 AND g.sha512=$2
 AND s.digest=$3 AND s.slot=$4 AND s.expires>statement_timestamp()
 AND k.id=$5 AND k.operation='test' AND k.state='running' AND k.expires>statement_timestamp()
 AND b.test_shared AND NOT (`+storeReleasedBuild+`) AND (`+testPermitLive+`)
 AND (p.owner_id=s.account_id OR EXISTS(SELECT FROM developer_testers t
       WHERE t.project=g.game AND t.account_id=s.account_id`+lockTester+`))`+lockJoin,
		clouddata.ProductionCanaryGame, q.build, q.session, q.slot, q.launch).Scan(&a.AccountID, &device, &a.Version, &permit, &start, &end, &a.Expires)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return clouddata.Scope{}, clouddata.ErrDenied
		}
		return clouddata.Scope{}, err
	}
	if len(device) != 32 || a.Expires.After(time.Now().Add(productionCanaryLifetime)) {
		return clouddata.Scope{}, clouddata.ErrDenied
	}
	if _, err = verifyScopedPermit(c.signer, clouddata.ProductionCanaryGame, q.build, permit, start, end); err != nil {
		return clouddata.Scope{}, clouddata.ErrDenied
	}
	a.Environment, a.Game, a.BuildSHA512 = "production", clouddata.ProductionCanaryGame, q.build
	a.CanDatabase, a.Device = true, hex.EncodeToString(device)
	return a, nil
}

func (c *productionCanary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Limit total concurrent DB work and body readers for this diagnostic.
	select {
	case c.busy <- struct{}{}:
		defer func() { <-c.busy }()
	default:
		w.Header().Set("Cache-Control", "private, no-store")
		http.Error(w, "canary unavailable", http.StatusTooManyRequests)
		return
	}
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(2 * time.Second))
	defer controller.SetReadDeadline(time.Time{})
	q, body, ok := c.input(w, r)
	if !ok {
		http.Error(w, "canary unavailable", http.StatusForbidden)
		return
	}
	defer clear(q.session)
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	resolve := func(ctx context.Context) (clouddata.Scope, error) { return c.current(ctx, c.db, q, false) }
	a, err := resolve(ctx)
	if err != nil {
		canaryError(w, err)
		return
	}
	probe, err := clouddata.NewProductionCanary(c.db, a.AccountID, q.launch, resolve,
		func(ctx context.Context, tx *sql.Tx, expected clouddata.Scope) error {
			actual, err := c.current(ctx, tx, q, r.Method == http.MethodPut)
			if err != nil || actual != expected {
				return clouddata.ErrDenied
			}
			return nil
		})
	if err != nil {
		canaryError(w, err)
		return
	}
	var schema, revision string
	var value json.RawMessage
	if r.Method == http.MethodPut {
		rev, e := probe.Create(ctx, body)
		if e != nil {
			canaryError(w, e)
			return
		}
		schema, revision = "1", strconv.FormatInt(rev, 10)
	} else {
		m, doc, e := probe.Get(ctx)
		if e != nil {
			canaryError(w, e)
			return
		}
		if m.Schema != 1 || len(doc) > 256 {
			canaryError(w, clouddata.ErrDenied)
			return
		}
		schema, revision, value = "1", strconv.FormatInt(m.Revision, 10), doc
	}
	w.Header().Set("Arclet-Schema", schema)
	w.Header().Set("Arclet-Revision", revision)
	if r.Method == http.MethodPut {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(value)
}

func canaryError(w http.ResponseWriter, err error) {
	status := http.StatusForbidden
	switch {
	case errors.Is(err, clouddata.ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, clouddata.ErrQuota):
		status = http.StatusTooManyRequests
	case errors.Is(err, clouddata.ErrMissing):
		status = http.StatusNotFound
	}
	http.Error(w, "canary unavailable", status)
}
