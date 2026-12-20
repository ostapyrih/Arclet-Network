package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestArchiveStoreFinalEnvelopeCeiling(t *testing.T) {
	for _, tc := range []struct {
		label, envelope string
		source, want    int64
		wantErr         error
	}{
		{"certified exactly 128", "embedded_key_verified", largeBuildLimit, largeBuildLimit, nil},
		{"short exactly 128 after signing", "envelope_only", largeBuildLimit - 128, largeBuildLimit, nil},
		{"one byte final overflow", "envelope_only", largeBuildLimit - 127, 0, errArchiveStoreOversize},
		{"unknown envelope", "other", largeBuildLimit, 0, errArchiveStoreInvalid},
		{"regular source does not use this path", "embedded_key_verified", githubFileLimit, 0, errArchiveStoreInvalid},
	} {
		t.Run(tc.label, func(t *testing.T) {
			got, err := predictArchiveFinalBytes(tc.source, tc.envelope)
			if got != tc.want || !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %d %v want %d %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestStoreDispatchMarksOnlyServerSelectedArchive(t *testing.T) {
	release := json.RawMessage(`{"id":7,"game":"sample","sha512":"hash"}`)
	for _, size := range []int64{0, largeBuildLimit} {
		mux := http.NewServeMux()
		mux.HandleFunc("POST /actions/workflows/publish.yml/dispatches", func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				Ref    string
				Inputs map[string]string
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Ref != "main" ||
				in.Inputs["release"] != string(release) || r.Header.Get("Authorization") != "Bearer fixture" {
				t.Errorf("wrong dispatch: %+v %v", in, err)
			}
			if raw, exists := in.Inputs["archived_source_bytes"]; (size > 0) != exists || (exists && raw != "134217728") {
				t.Errorf("wrong route marker for %d: %+v", size, in)
			}
			io.WriteString(w, `{"workflow_run_id":999}`)
		})
		srv := httptest.NewServer(mux)
		run, err := dispatchStoreWith(t.Context(), githubBuilds{api: srv.URL, client: srv.Client(), token: "fixture"}, release, size)
		srv.Close()
		if err != nil || run != 999 {
			t.Fatalf("dispatch failed: %d %v", run, err)
		}
	}
}

func TestLargeStoreRolloutRequiresStableSourceAndV2(t *testing.T) {
	for name, value := range map[string]string{"ARCLET_ENV": "production", "ARCLET_STORE_LARGE_PUBLISH": "1", "ARCLET_STORE_SOURCE_FETCH": "1",
		"ARCLET_STORE_SOURCE_REPOSITORY_ID": sourceFixtureRepo, "ARCLET_STORE_SOURCE_WORKFLOW_SHA": "",
		"ARCLET_STORE_SOURCE_REUSABLE_SHA": strings.Repeat("c", 40), "ARCLET_STORE_V2_RECONCILE": "1", "DEVELOPER_STORE_TOKEN": "fixture"} {
		t.Setenv(name, value)
	}
	if !storeLargePublishingReady() {
		t.Fatal("valid pinned release lane did not activate")
	}
	for _, name := range []string{"ARCLET_STORE_LARGE_PUBLISH", "ARCLET_STORE_SOURCE_FETCH", "ARCLET_STORE_SOURCE_REPOSITORY_ID",
		"ARCLET_STORE_SOURCE_REUSABLE_SHA", "ARCLET_STORE_V2_RECONCILE", "DEVELOPER_STORE_TOKEN"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "")
			if storeLargePublishingReady() {
				t.Fatal("release activated without required flag or workload pin")
			}
		})
	}
	t.Run("direct mode not eligible", func(t *testing.T) {
		t.Setenv("ARCLET_STORE_SOURCE_WORKFLOW_SHA", strings.Repeat("e", 40))
		if storeLargePublishingReady() {
			t.Fatal("direct mode must never dispatch a large production release")
		}
	})
}
