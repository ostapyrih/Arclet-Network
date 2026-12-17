package main

import "testing"

func TestDevelopmentBridgeBootDefaults(t *testing.T) {
	t.Setenv("ARCLET_ENV", "production")
	t.Setenv("ARCLET_ENABLE_TESTERS_BRIDGE_ISSUER", "0")
	t.Setenv("ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES", "0")
	t.Setenv("ARCLET_ENABLE_DEVELOPMENT_CLOUD_DATA", "0")
	t.Setenv("ARCLET_ENABLE_DEVELOPMENT_CLOUD_FILES", "0")
	if servers, err := startTestersBridgeIssuer(nil); err != nil || len(servers) != 0 {
		t.Fatal("default production unexpectedly enabled issuer")
	}
	if srv, err := startDevelopmentTLS(nil, nil, nil); err != nil || srv != nil {
		t.Fatal("default production unexpectedly enabled Development endpoint")
	}
	t.Setenv("ARCLET_ENABLE_DEVELOPMENT_CLOUD_DATA", "1")
	if srv, err := startDevelopmentTLS(nil, nil, nil); err == nil || srv != nil {
		t.Fatal("Cloud Data cannot be enabled on the public network mux")
	}
	t.Setenv("ARCLET_ENABLE_DEVELOPMENT_CLOUD_DATA", "0")
	t.Setenv("ARCLET_ENV", "development")
	t.Setenv("ARCLET_ENABLE_TESTERS_BRIDGE_ISSUER", "1")
	if servers, err := startTestersBridgeIssuer(nil); err == nil || len(servers) != 0 {
		t.Fatal("issuer cannot be enabled in Development")
	}
	t.Setenv("ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES", "1")
	t.Setenv("ARCLET_DEV_RUNTIME_AUTHORITY", "bridge")
	if srv, err := startDevelopmentTLS(nil, nil, nil); err == nil || srv != nil {
		t.Fatal("missing route trust did not fail closed")
	}
}

func TestSyntheticIssuerRoutingDefaults(t *testing.T) {
	t.Setenv("ARCLET_ENV", testersLabIssuerMode)
	// Even mistaken inheritance of a configured-looking token cannot enable
	// Store publisher for this lab-only mode.
	t.Setenv("DEVELOPER_STORE_TOKEN", "fixture-placeholder-not-a-credential")
	t.Setenv("ARCLET_ENABLE_TESTERS_BRIDGE_ISSUER", "0")
	if storePublishingConfigured() || allowPublicStoreWatch(testersLabIssuerMode) {
		t.Fatal("synthetic issuer would reconcile or dispatch a public Store release")
	}
	if !allowPublicStoreWatch("production") || issuerDatabase("production") != "arclet" || issuerDatabase(testersLabIssuerMode) != "arclet_testers_lab" ||
		issuerDatabase("development") != "" {
		t.Fatal("incorrect routing between isolated roles")
	}
	if listeners, err := startTestersBridgeIssuer(nil); err != nil || len(listeners) != 0 {
		t.Fatal("lab issuer must still be disabled with no explicit flag")
	}
	t.Setenv("ARCLET_ENABLE_TESTERS_BRIDGE_ISSUER", "1")
	if listeners, err := startTestersBridgeIssuer(nil); err == nil || len(listeners) != 0 {
		t.Fatal("lab issuer must fail closed without dedicated database and TLS")
	}
}
