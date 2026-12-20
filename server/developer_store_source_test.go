package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

const (
	sourceFixtureRepo = "58730012"
	sourceFixtureRun  = "50700012345" // exercise IDs beyond 32 bits
	sourceFixtureKID  = "local-store-fixture"
)

var sourceFixtureSHA = strings.Repeat("a", 40)

type sourceOIDCFixture struct {
	workload storeSourceWorkload
	signer   jose.Signer
}

func newSourceOIDCFixture(t *testing.T) sourceOIDCFixture {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	sign, err := jose.NewSigner(jose.SigningKey{
		Algorithm: jose.RS256,
		Key:       jose.JSONWebKey{Key: key, KeyID: sourceFixtureKID, Algorithm: string(jose.RS256), Use: "sig"},
	}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		t.Fatal(err)
	}
	jwks := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/.well-known/jwks" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{
			Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: sourceFixtureKID, Algorithm: string(jose.RS256), Use: "sig"}},
		})
	}))
	t.Cleanup(jwks.Close)
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), jwks.Client()), jwks.URL+"/.well-known/jwks")
	return sourceOIDCFixture{newStoreSourceWorkload(sourceFixtureRepo, sourceFixtureSHA, keys), sign}
}

func (f sourceOIDCFixture) token(t *testing.T, change map[string]any) string {
	t.Helper()
	now := time.Now().Truncate(time.Second)
	claims := map[string]any{
		"iss": storeSourceIssuer, "aud": storeSourceAudience, "sub": "repo:" + storeSourceRepository + ":ref:" + storeSourceRef,
		"iat": now.Unix(), "nbf": now.Add(-time.Second).Unix(), "exp": now.Add(5 * time.Minute).Unix(),
		"repository": storeSourceRepository, "repository_id": sourceFixtureRepo,
		"workflow_ref": storeSourceWorkflow, "workflow_sha": sourceFixtureSHA,
		"ref": storeSourceRef, "ref_type": "branch", "ref_protected": "true", "event_name": "workflow_dispatch",
		"run_id": sourceFixtureRun, "run_attempt": "1",
	}
	for name, val := range change {
		claims[name] = val
	}
	b, err := jwt.Signed(f.signer).Claims(claims).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestStoreSourceRejectsUnboundWorkloads(t *testing.T) {
	f := newSourceOIDCFixture(t)
	for _, tc := range []struct {
		name  string
		claim map[string]any
		want  error
	}{
		{"direct pin", nil, nil},
		{"protected bool form", map[string]any{"ref_protected": true}, nil},
		{"wrong audience", map[string]any{"aud": "repo-auth"}, errStoreSourceToken},
		{"additional audiences", map[string]any{"aud": []string{storeSourceAudience, "repo-auth"}}, errStoreSourceToken},
		{"wrong issuer", map[string]any{"iss": "https://example.invalid"}, errStoreSourceToken},
		{"expired", map[string]any{"exp": time.Now().Add(-time.Second).Unix()}, errStoreSourceToken},
		{"not before future beyond skew", map[string]any{"nbf": time.Now().Add(time.Minute).Unix()}, errStoreSourceToken},
		{"future issuance", map[string]any{"iat": time.Now().Add(time.Minute).Unix()}, errStoreSourceToken},
		{"overlong expiration", map[string]any{"exp": time.Now().Add(time.Hour).Unix()}, errStoreSourceToken},
		{"unprotected", map[string]any{"ref_protected": "false"}, errStoreSourceWorkload},
		{"absent protection", map[string]any{"ref_protected": nil}, errStoreSourceWorkload},
		{"wrong repo name", map[string]any{"repository": "wrong/other"}, errStoreSourceWorkload},
		{"recreated repo", map[string]any{"repository_id": "17"}, errStoreSourceWorkload},
		{"other run ref", map[string]any{"ref": "refs/heads/wip"}, errStoreSourceWorkload},
		{"tag", map[string]any{"ref_type": "tag"}, errStoreSourceWorkload},
		{"re-run", map[string]any{"run_attempt": "2"}, errStoreSourceWorkload},
		{"workflow_ref other file", map[string]any{"workflow_ref": storeSourceRepository + "/.github/workflows/other.yml@" + storeSourceRef}, errStoreSourceWorkload},
		{"workflow commit differs", map[string]any{"workflow_sha": strings.Repeat("b", 40)}, errStoreSourceWorkload},
		{"untrusted reusable workflow", map[string]any{"job_workflow_ref": "other/another/.github/workflows/export.yml@refs/heads/main"}, errStoreSourceWorkload},
		{"push not dispatch", map[string]any{"event_name": "push"}, errStoreSourceWorkload},
		{"invalid run ID", map[string]any{"run_id": "0507"}, errStoreSourceWorkload},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run, err := f.workload.authenticate(context.Background(), f.token(t, tc.claim))
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v want %v", err, tc.want)
			}
			if tc.want == nil && strconv.FormatInt(run.id, 10) != sourceFixtureRun {
				t.Fatalf("run identity truncated: %d", run.id)
			}
		})
	}
	rogue := newSourceOIDCFixture(t)
	if _, err := f.workload.authenticate(context.Background(), rogue.token(t, nil)); !errors.Is(err, errStoreSourceToken) {
		t.Fatal("forged token accepted", err)
	}
}

func TestStoreSourceDefaultsOffAndFailsClosed(t *testing.T) {
	t.Setenv("ARCLET_STORE_SOURCE_FETCH", "")
	if h, err := configuredStoreSource(nil); h != nil || err != nil {
		t.Fatal("default should not mount")
	}
	t.Setenv("ARCLET_STORE_SOURCE_FETCH", "1")
	t.Setenv("ARCLET_STORE_SOURCE_REPOSITORY_ID", "")
	t.Setenv("ARCLET_STORE_SOURCE_WORKFLOW_SHA", "")
	t.Setenv("ARCLET_STORE_SOURCE_REUSABLE_SHA", "")
	if h, err := configuredStoreSource(nil); h != nil || !errors.Is(err, errStoreSourceWorkload) {
		t.Fatal("incomplete pin accepted")
	}
	t.Setenv("ARCLET_STORE_SOURCE_REPOSITORY_ID", sourceFixtureRepo)
	t.Setenv("ARCLET_STORE_SOURCE_WORKFLOW_SHA", sourceFixtureSHA)
	t.Setenv("ARCLET_ENV", "development")
	if h, err := configuredStoreSource(nil); h != nil || !errors.Is(err, errStoreSourceWorkload) {
		t.Fatal("development should not mount")
	}
	t.Setenv("ARCLET_ENV", "production")
	if h, err := configuredStoreSource(nil); h == nil || err != nil {
		t.Fatal("valid pins did not mount", err)
	}
}

func TestStoreSourceReusableWorkflowPin(t *testing.T) {
	f := newSourceOIDCFixture(t)
	release := strings.Repeat("c", 40)
	f.workload.workflowSHA = ""
	f.workload.reusableSHA = release
	caller := strings.Repeat("b", 40)
	base := map[string]any{
		"workflow_sha": caller, "job_workflow_ref": storeSourceReusable + release, "job_workflow_sha": release,
	}
	for _, tc := range []struct {
		name  string
		delta map[string]any
		want  error
	}{
		{"new protected caller commit", nil, nil},
		{"later registry commit", map[string]any{"workflow_sha": strings.Repeat("d", 40)}, nil},
		{"direct job", map[string]any{"job_workflow_ref": nil, "job_workflow_sha": nil}, errStoreSourceWorkload},
		{"mutable alias", map[string]any{"job_workflow_ref": storeSourceReusable + storeSourceRef}, errStoreSourceWorkload},
		{"wrong callee SHA claim", map[string]any{"job_workflow_sha": caller}, errStoreSourceWorkload},
		{"wrong callee ref SHA", map[string]any{"job_workflow_ref": storeSourceReusable + caller}, errStoreSourceWorkload},
		{"wrong caller workflow", map[string]any{"workflow_ref": storeSourceReusable + caller}, errStoreSourceWorkload},
		{"invalid caller SHA", map[string]any{"workflow_sha": strings.Repeat("0", 40)}, errStoreSourceWorkload},
		{"wrong repo ID", map[string]any{"repository_id": "17"}, errStoreSourceWorkload},
		{"not protected", map[string]any{"ref_protected": "false"}, errStoreSourceWorkload},
		{"push", map[string]any{"event_name": "push"}, errStoreSourceWorkload},
		{"rerun", map[string]any{"run_attempt": "2"}, errStoreSourceWorkload},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := map[string]any{}
			for k, v := range base {
				claims[k] = v
			}
			for k, v := range tc.delta {
				claims[k] = v
			}
			run, err := f.workload.authenticate(context.Background(), f.token(t, claims))
			if !errors.Is(err, tc.want) || err == nil && strconv.FormatInt(run.id, 10) != sourceFixtureRun {
				t.Fatalf("got %v and run %d; expected %v", err, run.id, tc.want)
			}
		})
	}
	t.Setenv("ARCLET_ENV", "production")
	t.Setenv("ARCLET_STORE_SOURCE_FETCH", "1")
	t.Setenv("ARCLET_STORE_SOURCE_REPOSITORY_ID", sourceFixtureRepo)
	t.Setenv("ARCLET_STORE_SOURCE_WORKFLOW_SHA", caller)
	t.Setenv("ARCLET_STORE_SOURCE_REUSABLE_SHA", release)
	if handler, err := configuredStoreSource(nil); handler != nil || !errors.Is(err, errStoreSourceWorkload) {
		t.Fatal("configured both identity modes")
	}
	t.Setenv("ARCLET_STORE_SOURCE_WORKFLOW_SHA", "")
	if handler, err := configuredStoreSource(nil); handler == nil || err != nil {
		t.Fatal("failed to configure reusable-only workload", err)
	}
}
