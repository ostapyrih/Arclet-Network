package main

// Startup configuration only. All routes have separate fixed listeners and
// require explicit configuration; the public Network mux is never modified.
import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"
)

const bridgeIssuerAddr = ":8444"
const bridgeCurrentAddr = ":8445"

type developmentExtraMount func(context.Context, *http.ServeMux, devCredentialConfig) error

func developmentBridgeMux(ctx context.Context, c devCredentialConfig, extra developmentExtraMount) (http.Handler, error) {
	if !flagEnabled("ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES") || os.Getenv("ARCLET_ENV") != "development" ||
		c.Audience == arcletProductionOrigin || c.Audience == c.Issuer || c.Audience == "" || c.Issuer == "" ||
		!developmentDBReady(ctx, c.DB, true) {
		return nil, errors.New("dedicated Development bridge database or configuration invalid")
	}
	authority, ok := c.Authority.(devBridgeAuthority)
	if !ok || authority.db != c.DB || authority.issuer == c.Issuer || authority.issuer == c.Audience ||
		parseDevOrigin(authority.issuer).url == "" || authority.client == nil || len(authority.autoMetadata) != ed25519.PublicKeySize {
		return nil, errors.New("Development bridge authority is incomplete")
	}
	transport, ok := authority.client.Transport.(*http.Transport)
	if !ok || transport.TLSClientConfig == nil || transport.TLSClientConfig.InsecureSkipVerify ||
		transport.TLSClientConfig.RootCAs == nil || len(transport.TLSClientConfig.Certificates) != 1 {
		return nil, errors.New("Development bridge current-rights mTLS trust incomplete")
	}
	mux := http.NewServeMux()
	if !mountDevelopmentCredentials(mux, c) {
		return nil, errors.New("Development bridge verifier configuration invalid")
	}
	if extra != nil {
		if err := extra(ctx, mux, c); err != nil {
			return nil, err
		}
	} else if cloudDataRequested() {
		return nil, errors.New("Cloud Data enabled without an inspected mount policy")
	}
	return mux, nil
}

func developmentDBReady(ctx context.Context, db *sql.DB, bridge bool) bool {
	if db == nil {
		return false
	}
	var name string
	var base, projected bool
	err := db.QueryRowContext(ctx, `SELECT current_database(),
 to_regclass('public.development_service_credentials') IS NOT NULL AND to_regclass('public.development_service_bindings') IS NOT NULL,
 to_regclass('public.development_bridge_subjects') IS NOT NULL AND to_regclass('public.development_bridge_projects') IS NOT NULL`).
		Scan(&name, &base, &projected)
	return err == nil && name == "arclet_development" && base && (!bridge || projected)
}

func configuredDevBridge(ctx context.Context, db *sql.DB, meter func(string, consumption), extra developmentExtraMount, matches *hub) (http.Handler, error) {
	audience := os.Getenv("ARCLET_DEVELOPMENT_ORIGIN")
	issuer := os.Getenv("ARCLET_DEV_BRIDGE_ISSUER_ORIGIN")
	current := os.Getenv("ARCLET_DEV_BRIDGE_CURRENT_ORIGIN")
	attestation, e1 := fixedKey("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY")
	verified, e2 := fixedKey("ARCLET_DEV_DELEGATION_PUBLIC_KEY")
	nbf, end, e3 := activeBridgeKeyInterval("ARCLET_DEV_DELEGATION")
	kid := os.Getenv("ARCLET_DEV_DELEGATION_KEY_ID")
	roots, e4 := rootsAt("ARCLET_DEV_BRIDGE_SERVER_CA_FILE")
	cert, e5 := readTLSIdentity("ARCLET_DEV_BRIDGE_CLIENT")
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || equal(attestation, verified) || !nickRE.MatchString(kid) {
		return nil, errors.New("Development bridge key, pin, interval or mTLS configuration invalid")
	}
	private := flagEnabled("ARCLET_ENABLE_PRIVATE_MULTIPLAYER")
	if private && (matches == nil || matches.db != db || !matches.runtimeHealthy.Load() || !privateMatchHost(os.Getenv("MATCH_HOST")) || cloudDataRequested()) {
		return nil, errors.New("private multiplayer requires its own Development bridge and UDP host")
	}
	auth := devBridgeAuthority{db: db, issuer: current, autoMetadata: attestation, allowPrivateWASM: private, client: &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}},
	}}
	if private {
		extra = func(_ context.Context, mux *http.ServeMux, c devCredentialConfig) error {
			h, err := developmentMultiplayerAdmissionHandler(c, matches.privateMultiplayerDispatch(os.Getenv("MATCH_HOST")))
			if err != nil {
				return err
			}
			mux.Handle("POST "+developmentMultiplayerPath, h)
			return nil
		}
	}
	return developmentBridgeMux(ctx, devCredentialConfig{
		DB: db, Issuer: issuer, Audience: audience, Keys: map[string]devTrustedKey{kid: {Public: verified, NotBefore: nbf, NotAfter: end}},
		Authority: auth, Meter: meter, scope: bridgeRegistrationScope(attestation),
	}, extra)
}

func flagEnabled(k string) bool { return os.Getenv(k) == "1" }
func fixedKey(k string) ([]byte, error) {
	raw, err := hex.DecodeString(os.Getenv(k))
	if err != nil || len(raw) != 32 || equal(raw, make([]byte, 32)) {
		return nil, errors.New("required 32 byte bridge key missing")
	}
	return raw, nil
}
func activeBridgeKeyInterval(prefix string) (time.Time, time.Time, error) {
	start, e1 := time.Parse(time.RFC3339, os.Getenv(prefix+"_VALID_FROM"))
	end, e2 := time.Parse(time.RFC3339, os.Getenv(prefix+"_VALID_UNTIL"))
	now := time.Now()
	if e1 != nil || e2 != nil || now.Before(start) || !now.Before(end) {
		return time.Time{}, time.Time{}, errors.New("bridge key interval is inactive")
	}
	return start, end, nil
}
func rootsAt(k string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(os.Getenv(k))
	if err != nil {
		return nil, err
	}
	ca := x509.NewCertPool()
	if !ca.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid trust root bundle")
	}
	return ca, nil
}
func readTLSIdentity(prefix string) (tls.Certificate, error) {
	cert, err := tls.LoadX509KeyPair(os.Getenv(prefix+"_CERT_FILE"), os.Getenv(prefix+"_KEY_FILE"))
	now := time.Now()
	if err != nil || cert.Leaf == nil || now.Before(cert.Leaf.NotBefore) || !now.Before(cert.Leaf.NotAfter) {
		return tls.Certificate{}, errors.New("bridge certificate or key invalid")
	}
	return cert, nil
}
func originCert(prefix, origin string) (tls.Certificate, error) {
	c, err := readTLSIdentity(prefix)
	u, e := url.Parse(origin)
	if err != nil || e != nil || c.Leaf.VerifyHostname(u.Hostname()) != nil {
		return tls.Certificate{}, errors.New("bridge origin TLS certificate invalid")
	}
	return c, nil
}

type issuerBoot struct {
	origin, current, audience string
	db                        *sql.DB
	attestation, seal, alias  []byte
	signer                    ed25519.PrivateKey
	kid                       string
	clientKey                 [32]byte
	keyUntil                  time.Time
}

func (b issuerBoot) handlers() (http.Handler, http.Handler, error) {
	if parseDevOrigin(b.origin).url == "" || parseDevOrigin(b.current).url == "" || parseDevOrigin(b.audience).url == "" ||
		b.origin == b.current || b.origin == b.audience || b.current == b.audience || b.audience == arcletProductionOrigin ||
		b.db == nil || len(b.signer) != ed25519.PrivateKeySize || !nickRE.MatchString(b.kid) || b.clientKey == [32]byte{} ||
		len(b.attestation) != ed25519.PublicKeySize || equal(b.attestation, b.signer.Public().(ed25519.PublicKey)) {
		return nil, nil, errors.New("issuer and current-rights hosts or verifier trust invalid")
	}
	a := prodBridgeAuthority{db: b.db, attestation: b.attestation, seal: b.seal, alias: b.alias, audience: b.audience}
	if _, err := a.secretBox(); err != nil {
		return nil, nil, err
	}
	public := http.NewServeMux()
	internal := http.NewServeMux()
	delegate := devIssuer(devIssueConfig{Issuer: b.origin, Audience: b.audience, KeyID: b.kid, Signer: b.signer, Authority: a})
	public.HandleFunc("POST /api/v1/services/delegate", func(w http.ResponseWriter, r *http.Request) {
		if !time.Now().Before(b.keyUntil) {
			devDeny(w, nil)
			return
		}
		delegate.ServeHTTP(w, r)
	})
	internal.Handle("POST "+bridgeCurrentPath, a.readHandler(parseDevOrigin(b.current), b.clientKey))
	return public, internal, nil
}

const testersLabIssuerMode = "testers-lab-issuer"

func issuerDatabase(mode string) string {
	switch mode {
	case "production":
		return "arclet"
	case testersLabIssuerMode:
		return "arclet_testers_lab"
	default:
		return ""
	}
}

func allowPublicStoreWatch(mode string) bool {
	return mode != "development" && mode != testersLabIssuerMode
}

func issuerDatabaseReady(ctx context.Context, db *sql.DB, mode string) bool {
	expected := issuerDatabase(mode)
	if db == nil || expected == "" {
		return false
	}
	var actual string
	return db.QueryRowContext(ctx, "SELECT current_database()").Scan(&actual) == nil && actual == expected
}

func startTestersBridgeIssuer(db *sql.DB) ([]*http.Server, error) {
	if !flagEnabled("ARCLET_ENABLE_TESTERS_BRIDGE_ISSUER") {
		return nil, nil
	}
	mode := os.Getenv("ARCLET_ENV")
	if issuerDatabase(mode) == "" || db == nil {
		return nil, errors.New("issuer requires explicit Production or synthetic lab issuer mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if !issuerDatabaseReady(ctx, db, mode) {
		return nil, errors.New("issuer requires the dedicated database for its configured mode")
	}
	origins := issuerBoot{origin: os.Getenv("ARCLET_BRIDGE_ISSUER_ORIGIN"), current: os.Getenv("ARCLET_BRIDGE_CURRENT_ORIGIN"),
		audience: os.Getenv("ARCLET_BRIDGE_DEV_AUDIENCE"), db: db, kid: os.Getenv("ARCLET_BRIDGE_DELEGATION_KEY_ID")}
	if mode == testersLabIssuerMode && (origins.origin == arcletProductionOrigin || origins.current == arcletProductionOrigin) {
		return nil, errors.New("synthetic issuer cannot use a Production Arclet Network origin")
	}
	seed, e1 := fixedKey("ARCLET_BRIDGE_DELEGATION_SEED")
	attestation, e2 := fixedKey("ARCLET_BRIDGE_TEST_PUBLIC_KEY")
	seal, e3 := fixedKey("ARCLET_BRIDGE_REFERENCE_KEY")
	alias, e4 := fixedKey("ARCLET_BRIDGE_ALIAS_KEY")
	clientKey, e5 := fixedKey("ARCLET_BRIDGE_CURRENT_CLIENT_SPKI_SHA256")
	_, keyUntil, e6 := activeBridgeKeyInterval("ARCLET_BRIDGE_DELEGATION")
	publicCert, e7 := originCert("ARCLET_BRIDGE_ISSUER_TLS", origins.origin)
	internalCert, e8 := originCert("ARCLET_BRIDGE_CURRENT_TLS", origins.current)
	clientCA, e9 := rootsAt("ARCLET_BRIDGE_CURRENT_CLIENT_CA_FILE")
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || e6 != nil || e7 != nil || e8 != nil || e9 != nil ||
		equal(seed, seal) || equal(seed, alias) {
		clear(seed)
		return nil, errors.New("issuer keys, certificates, origin pins or intervals invalid")
	}
	origins.signer = ed25519.NewKeyFromSeed(seed)
	origins.keyUntil = keyUntil
	clear(seed)
	origins.attestation, origins.seal, origins.alias = attestation, seal, alias
	copy(origins.clientKey[:], clientKey)
	pub, intl, err := origins.handlers()
	if err != nil {
		return nil, err
	}
	pubListen, err := net.Listen("tcp", bridgeIssuerAddr)
	if err != nil {
		return nil, errors.New("issuer TLS listener unavailable")
	}
	intlListen, err := net.Listen("tcp", bridgeCurrentAddr)
	if err != nil {
		pubListen.Close()
		return nil, errors.New("current-rights mTLS listener unavailable")
	}
	pubServer := serveBridge(pubListen, pub, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{publicCert}})
	intlServer := serveBridge(intlListen, intl, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{internalCert},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clientCA})
	return []*http.Server{pubServer, intlServer}, nil
}

func serveBridge(ln net.Listener, h http.Handler, tlsConfig *tls.Config) *http.Server {
	s := &http.Server{Handler: h, TLSConfig: tlsConfig, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 6 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
	go func() {
		if err := s.ServeTLS(ln, "", ""); err != nil && err != http.ErrServerClosed {
			log.Print("Testers bridge listener stopped")
		}
	}()
	return s
}

func cloudDataRequested() bool {
	return flagEnabled("ARCLET_ENABLE_DEVELOPMENT_CLOUD_DATA") || flagEnabled("ARCLET_ENABLE_DEVELOPMENT_CLOUD_FILES")
}
