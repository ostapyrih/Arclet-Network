package main

import (
	"crypto/ed25519"
	"encoding/hex"
	"net/http"
	"os"
	"time"
)

// Mount only on the dedicated TLS listener with a verified Dev authority.
// The normal Arclet API mux is never passed here.
func mountDevelopmentCredentials(mux *http.ServeMux, c devCredentialConfig) bool {
	if mux == nil || !developmentTrustReady(c) {
		return false
	}
	h := devCredentials(c)
	mux.Handle("POST /api/v1/services/exchange", h)
	mux.Handle("POST /api/v1/services/scoped-preflight", h)
	mux.Handle("POST /api/v1/services/scoped-lobby", h)
	return true
}

func developmentTrustReady(c devCredentialConfig) bool {
	if os.Getenv("ARCLET_ENV") != "development" ||
		os.Getenv("ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES") != "1" ||
		c.DB == nil || c.Authority == nil {
		return false
	}
	issuer, audience := parseDevOrigin(c.Issuer), parseDevOrigin(c.Audience)
	if issuer.url == "" || audience.url == "" || (issuer == audience && !c.singleDevOrigin) || len(c.Keys) == 0 {
		return false
	}
	at28, err := hex.DecodeString(os.Getenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY"))
	zero := make([]byte, ed25519.PublicKeySize)
	if err != nil || len(at28) != ed25519.PublicKeySize || equal(at28, zero) {
		return false
	}
	now := time.Now()
	if c.Clock != nil {
		now = c.Clock()
	}
	active := false
	for id, key := range c.Keys {
		if !nickRE.MatchString(id) || len(key.Public) != ed25519.PublicKeySize ||
			equal(key.Public, zero) || equal(key.Public, at28) || !key.NotBefore.Before(key.NotAfter) {
			return false
		}
		active = active || (!now.Before(key.NotBefore) && now.Before(key.NotAfter))
	}
	return active
}
