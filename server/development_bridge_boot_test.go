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
