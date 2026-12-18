package main

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"database/sql"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync/atomic"
	"time"
)

const devTLSAddr = ":8443"

// Separate lab hosts cannot use the known Production Arclet Network origin.
const arcletProductionOrigin = "https://arclet.ostapyrih.com"

func developmentTLSHandler(ctx context.Context, db *sql.DB, origin string, signer ed25519.PrivateKey, kid string, nbf, end time.Time, meter func(string, consumption)) (http.Handler, error) {
	if os.Getenv("ARCLET_ENV") != "development" || os.Getenv("ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES") != "1" ||
		parseDevOrigin(origin).url == "" || origin == arcletProductionOrigin || !nickRE.MatchString(kid) || len(signer) != ed25519.PrivateKeySize || db == nil {
		return nil, errors.New("Development credentials configuration is incomplete")
	}
	if !developmentDBReady(ctx, db, false) {
		return nil, errors.New("dedicated Development DB or credential schema unavailable")
	}
	authority := devSQLAuthority{DB: db}
	mux := http.NewServeMux()
	cfg := devCredentialConfig{DB: db, Issuer: origin, Audience: origin, singleDevOrigin: true, Authority: authority,
		Keys: map[string]devTrustedKey{kid: {Public: signer.Public().(ed25519.PublicKey), NotBefore: nbf, NotAfter: end}}, Meter: meter}
	if !mountDevelopmentCredentials(mux, cfg) {
		return nil, errors.New("Development credential trust is incomplete")
	}
	mux.Handle("POST /api/v1/services/delegate", devIssuer(devIssueConfig{
		Issuer: origin, Audience: origin, singleDevOrigin: true, KeyID: kid, Signer: signer, Authority: authority,
	}))
	return mux, nil
}

func startDevelopmentTLS(db *sql.DB, matches *hub, extra developmentExtraMount) (*http.Server, error) {
	if flagEnabled("ARCLET_ENABLE_PRIVATE_MULTIPLAYER") &&
		(!flagEnabled("ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES") || os.Getenv("ARCLET_DEV_RUNTIME_AUTHORITY") != "bridge") {
		return nil, errors.New("private multiplayer requires scoped Development bridge authority")
	}
	if !flagEnabled("ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES") {
		if cloudDataRequested() {
			return nil, errors.New("Cloud Data requires the dedicated Development listener")
		}
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	origin := os.Getenv("ARCLET_DEVELOPMENT_ORIGIN")
	meter := func(game string, cost consumption) { matches.usage.record(game, 0, cost) }
	var h http.Handler
	var err error
	switch os.Getenv("ARCLET_DEV_RUNTIME_AUTHORITY") {
	case "bridge":
		h, err = configuredDevBridge(ctx, db, meter, extra, matches)
	case "", "lab":
		if cloudDataRequested() {
			return nil, errors.New("Cloud Data requires the explicitly configured bridge authority in this rollout")
		}
		keyid := os.Getenv("ARCLET_DEV_DELEGATION_KEY_ID")
		seed, e1 := fixedKey("ARCLET_DEV_DELEGATION_SEED")
		nbf, end, e2 := activeBridgeKeyInterval("ARCLET_DEV_DELEGATION")
		if e1 != nil || e2 != nil {
			clear(seed)
			return nil, errors.New("Development delegation signing key or interval invalid")
		}
		signer := ed25519.NewKeyFromSeed(seed)
		clear(seed)
		h, err = developmentTLSHandler(ctx, db, origin, signer, keyid, nbf, end, meter)
	default:
		return nil, errors.New("unknown Development authority")
	}
	if err != nil {
		return nil, err
	}
	cert, err := tls.LoadX509KeyPair(os.Getenv("ARCLET_DEV_TLS_CERT_FILE"), os.Getenv("ARCLET_DEV_TLS_KEY_FILE"))
	u, _ := url.Parse(origin)
	if err != nil || cert.Leaf == nil || cert.Leaf.VerifyHostname(u.Hostname()) != nil ||
		time.Now().Before(cert.Leaf.NotBefore) || !time.Now().Before(cert.Leaf.NotAfter) {
		return nil, errors.New("Development backend TLS certificate incompatible with configured origin")
	}
	listener, err := net.Listen("tcp", devTLSAddr)
	if err != nil {
		return nil, errors.New("Development TLS listener unavailable")
	}
	srv := &http.Server{Addr: devTLSAddr, Handler: h,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 6 * time.Second, WriteTimeout: 7 * time.Second, IdleTimeout: 20 * time.Second, MaxHeaderBytes: 8192}
	// Run only for the enabled, validated Development DB and stop with the listener.
	var stopped atomic.Bool
	srv.RegisterOnShutdown(func() { stopped.Store(true) })
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			if stopped.Load() {
				return
			}
			pruneCtx, done := context.WithTimeout(context.Background(), 2*time.Second)
			_, e1 := db.ExecContext(pruneCtx, `DELETE FROM development_service_credentials WHERE credential_digest IN (
 SELECT credential_digest FROM development_service_credentials WHERE GREATEST(valid_until,replay_until)<statement_timestamp() LIMIT 128)`)
			_, e2 := db.ExecContext(pruneCtx, `DELETE FROM development_service_bindings WHERE device_alias IN (
 SELECT device_alias FROM development_service_bindings WHERE valid_until<statement_timestamp() LIMIT 128)`)
			done()
			if e1 != nil || e2 != nil {
				log.Print("Development credential cleanup deferred")
			}
		}
	}()
	go func() {
		defer stopped.Store(true)
		if err := srv.ServeTLS(listener, "", ""); err != nil && err != http.ErrServerClosed {
			log.Print("Development TLS service stopped")
		}
	}()
	return srv, nil
}
