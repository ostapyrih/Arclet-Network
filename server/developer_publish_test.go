package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestDispatchStorePreservesOrdinaryPublishContract(t *testing.T) {
	const payload = `{"id":42,"game":"normal","sha512":"fixture"}`
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var dispatch struct {
			Ref    string
			Inputs map[string]string
		}
		if r.Method != "POST" || r.URL.Path != "/actions/workflows/publish.yml/dispatches" ||
			r.Header.Get("Authorization") != "Bearer fixture" ||
			json.NewDecoder(r.Body).Decode(&dispatch) != nil || dispatch.Ref != "main" ||
			len(dispatch.Inputs) != 1 || dispatch.Inputs["release"] != payload {
			t.Errorf("unexpected workflow dispatch contract: %+v", dispatch)
			w.WriteHeader(400)
			return
		}
		w.Write([]byte(`{"workflow_run_id":1234}`))
	}))
	defer github.Close()
	run, err := dispatchStoreWith(t.Context(), githubBuilds{api: github.URL, token: "fixture", client: github.Client()}, json.RawMessage(payload))
	if err != nil || run != 1234 {
		t.Fatalf("ordinary publication failed: %d (%v)", run, err)
	}
}

func TestPrivateGitHubBuildsAfterArchiveReaderRetired(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_STORAGE") != "1" {
		t.Skip("requires temporary loopback PostgreSQL")
	}
	_, dsn := isolatedLoopbackDSN(t)
	t.Setenv("ARCLET_LISTING_TEST_DSN", dsn)
	t.Run("owner_upload_and_reviewer_approval", TestSourceReleaseFlow)
	t.Run("listing_review_and_dispatch_generation", TestDeveloperListingReview)
	t.Run("achievement_publication", TestAchievementReleasePublisherHTTP)
	t.Run("tester_groups", TestTesterGroupsHTTP)
}
