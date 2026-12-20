package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

// Fixed GitHub Actions identity provider. No caller-supplied key, discovery
// host or remote redirect is allowed; OIDC verifies signature and issuer.
const (
	storeSourceIssuer      = "https://token.actions.githubusercontent.com"
	storeSourceJWKS        = storeSourceIssuer + "/.well-known/jwks"
	storeSourceAudience    = "arclet-store-builds"
	storeSourceRepository  = "ostapyrih/Arclet-Store"
	storeSourceRef         = "refs/heads/main"
	storeSourceWorkflow    = storeSourceRepository + "/.github/workflows/publish.yml@" + storeSourceRef
	storeSourceReusable    = storeSourceRepository + "/.github/workflows/publish-archived.yml@"
	storeSourcePath        = "/api/v1/internal/store-builds/{review}/{game}/{source_sha512}"
	storeSourceClockSkew   = 30 * time.Second
	storeSourceMaxTokenAge = 15 * time.Minute
	storeSourcePendingAge  = 2 * time.Minute
)

var (
	errStoreSourceToken    = errors.New("invalid workload identity")
	errStoreSourceWorkload = errors.New("unapproved workflow identity")
	errStoreSourceVerifier = errors.New("identity verification unavailable")
	errStoreSourceMissing  = errors.New("approved source unavailable")
	errStoreSourcePending  = errors.New("workflow run pending registration")
	workflowCommitSHA      = regexp.MustCompile(`^[a-f0-9]{40}$`)
)

type storeSourceWorkload struct {
	repositoryID string
	workflowSHA  string // exact caller commit in direct mode only
	reusableSHA  string // exact callee commit in reusable mode only
	verifier     *oidc.IDTokenVerifier
}

type storeRun struct {
	id      int64
	issued  time.Time
	expires time.Time
}

func parseStoreSourceID(raw string) (int64, bool) {
	n, err := strconv.ParseInt(raw, 10, 64)
	return n, err == nil && n > 0 && raw == strconv.FormatInt(n, 10)
}

func configuredStoreSource(db *sql.DB) (http.Handler, error) {
	if os.Getenv("ARCLET_STORE_SOURCE_FETCH") != "1" {
		return nil, nil
	}
	// The separate Development/Testers databases must not get a signing input.
	if realm := os.Getenv("ARCLET_ENV"); realm != "" && realm != "production" {
		return nil, errStoreSourceWorkload
	}
	repoID := os.Getenv("ARCLET_STORE_SOURCE_REPOSITORY_ID")
	directSHA := os.Getenv("ARCLET_STORE_SOURCE_WORKFLOW_SHA")
	reusableSHA := os.Getenv("ARCLET_STORE_SOURCE_REUSABLE_SHA")
	if _, ok := parseStoreSourceID(repoID); !ok || (directSHA == "") == (reusableSHA == "") ||
		directSHA != "" && !validStoreWorkflowSHA(directSHA) ||
		reusableSHA != "" && !validStoreWorkflowSHA(reusableSHA) {
		return nil, errStoreSourceWorkload
	}
	client := &http.Client{Timeout: 4 * time.Second, Transport: storeSourceJWKSTransport{}, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), client), storeSourceJWKS)
	workload := newStoreSourceWorkload(repoID, directSHA, keys)
	workload.reusableSHA = reusableSHA
	return storeSourceHTTP(db, workload), nil
}

func validStoreWorkflowSHA(sha string) bool {
	return workflowCommitSHA.MatchString(sha) && sha != strings.Repeat("0", 40)
}

func (workload storeSourceWorkload) matchWorkflow(callerSHA, calleeRef, calleeSHA string) bool {
	if (workload.workflowSHA == "") == (workload.reusableSHA == "") || !validStoreWorkflowSHA(callerSHA) {
		return false
	}
	if workload.reusableSHA != "" {
		// Code that can obtain the token is the immutable reusable job.
		// Registry-only commits may still advance protected caller main.
		return validStoreWorkflowSHA(workload.reusableSHA) &&
			calleeRef == storeSourceReusable+workload.reusableSHA && calleeSHA == workload.reusableSHA
	}
	// The separate direct migration mode retains the existing strict pin.
	return callerSHA == workload.workflowSHA &&
		(calleeRef == "" && calleeSHA == "" || calleeRef == storeSourceWorkflow && calleeSHA == callerSHA)
}

// Limit bytes even on key refresh. The official issuer is the only permitted
// remote; no redirect, credentials, or request-derived URL are used.
type storeSourceJWKSTransport struct{}

func (storeSourceJWKSTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet || req.URL.String() != storeSourceJWKS {
		return nil, errStoreSourceVerifier
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	const maxKeyBytes = 128 << 10
	if resp.StatusCode != http.StatusOK || resp.ContentLength > maxKeyBytes {
		return nil, errStoreSourceVerifier
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxKeyBytes+1))
	if err != nil || len(raw) > maxKeyBytes {
		return nil, errStoreSourceVerifier
	}
	resp.Body = io.NopCloser(bytes.NewReader(raw))
	return resp, nil
}

type storeSourceKeyObservation struct{ unavailable bool }
type storeSourceKeyContext struct{}
type storeSourceObservedKeys struct{ oidc.KeySet }

// The library's verification error does not wrap its underlying source
// error. Preserve only a retryable bit, never the token or raw issuer error.
func (keys storeSourceObservedKeys) VerifySignature(ctx context.Context, jwt string) ([]byte, error) {
	blob, err := keys.KeySet.VerifySignature(ctx, jwt)
	if observed, ok := ctx.Value(storeSourceKeyContext{}).(*storeSourceKeyObservation); ok && err != nil {
		var remote *url.Error
		observed.unavailable = errors.Is(err, errStoreSourceVerifier) || errors.As(err, &remote) || ctx.Err() != nil
	}
	return blob, err
}

func newStoreSourceWorkload(repoID, sha string, keys oidc.KeySet) storeSourceWorkload {
	v := oidc.NewVerifier(storeSourceIssuer, storeSourceObservedKeys{keys}, &oidc.Config{
		ClientID: storeSourceAudience, SupportedSigningAlgs: []string{oidc.RS256},
	})
	return storeSourceWorkload{repositoryID: repoID, workflowSHA: sha, verifier: v}
}

func (workload storeSourceWorkload) authenticate(ctx context.Context, raw string) (storeRun, error) {
	observed := new(storeSourceKeyObservation)
	t, err := workload.verifier.Verify(context.WithValue(ctx, storeSourceKeyContext{}, observed), raw)
	if err != nil {
		if ctx.Err() != nil || observed.unavailable {
			return storeRun{}, errStoreSourceVerifier
		}
		return storeRun{}, errStoreSourceToken
	}
	var claims struct {
		Repository     string          `json:"repository"`
		RepositoryID   string          `json:"repository_id"`
		WorkflowRef    string          `json:"workflow_ref"`
		WorkflowSHA    string          `json:"workflow_sha"`
		JobWorkflowRef string          `json:"job_workflow_ref"`
		JobWorkflowSHA string          `json:"job_workflow_sha"`
		Ref            string          `json:"ref"`
		RefType        string          `json:"ref_type"`
		RefProtected   json.RawMessage `json:"ref_protected"`
		Event          string          `json:"event_name"`
		RunID          string          `json:"run_id"`
		RunAttempt     string          `json:"run_attempt"`
		NotBefore      int64           `json:"nbf"`
	}
	if err := t.Claims(&claims); err != nil {
		return storeRun{}, errStoreSourceToken
	}
	now := time.Now()
	nbf := time.Unix(claims.NotBefore, 0)
	if len(t.Audience) != 1 || t.Audience[0] != storeSourceAudience || t.Subject == "" ||
		t.IssuedAt.IsZero() || t.IssuedAt.After(now.Add(storeSourceClockSkew)) ||
		!t.Expiry.After(now) || t.Expiry.Before(t.IssuedAt) || t.Expiry.Sub(t.IssuedAt) > storeSourceMaxTokenAge ||
		claims.NotBefore <= 0 || nbf.After(now.Add(storeSourceClockSkew)) || !nbf.Before(t.Expiry) {
		return storeRun{}, errStoreSourceToken
	}
	runID, validRun := parseStoreSourceID(claims.RunID)
	if !validRun || claims.RunAttempt != "1" || claims.RepositoryID != workload.repositoryID || claims.Repository != storeSourceRepository ||
		claims.Ref != storeSourceRef || claims.RefType != "branch" ||
		(string(claims.RefProtected) != `"true"` && string(claims.RefProtected) != "true") ||
		claims.Event != "workflow_dispatch" || claims.WorkflowRef != storeSourceWorkflow ||
		!workload.matchWorkflow(claims.WorkflowSHA, claims.JobWorkflowRef, claims.JobWorkflowSHA) {
		return storeRun{}, errStoreSourceWorkload
	}
	return storeRun{id: runID, issued: t.IssuedAt, expires: t.Expiry}, nil
}

func approvedStoreSource(ctx context.Context, db *sql.DB, review int64, game, hash string, run storeRun, reusable bool) (int64, error) {
	var (
		size            int64
		bound           sql.NullInt64
		dispatched, now time.Time
	)
	err := db.QueryRowContext(ctx, `SELECT b.bytes,s.workflow_run,s.dispatch_at,statement_timestamp()
 FROM developer_submissions s JOIN developer_builds b ON b.project=s.project AND b.sha512=s.sha512
 WHERE s.id=$1 AND s.project=$2 AND s.sha512=$3 AND s.status='approved' AND NOT s.listing_only AND NOT s.workflow_failed
 AND s.dispatch_at<=statement_timestamp() AND s.dispatch_at>statement_timestamp()-interval '30 minutes'
 AND EXISTS(SELECT FROM developer_reviewers r WHERE r.account_id=s.reviewer_id)
 AND b.bytes>$4 AND b.bytes<=$5
 AND (NOT $6::boolean OR (s.archive_source_bytes=b.bytes AND s.archive_final_bytes IS NOT NULL))`,
		review, game, hash, githubFileLimit, largeBuildLimit, reusable).
		Scan(&size, &bound, &dispatched, &now)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errStoreSourceMissing
	}
	if err != nil {
		return 0, err
	}
	if run.issued.Add(storeSourceClockSkew).Before(dispatched) || !now.Before(run.expires) {
		return 0, errStoreSourceMissing
	}
	if !bound.Valid {
		if now.Sub(dispatched) <= storeSourcePendingAge {
			return 0, errStoreSourcePending
		}
		return 0, errStoreSourceMissing
	}
	if bound.Int64 != run.id {
		return 0, errStoreSourceMissing
	}
	return size, nil
}

func storeSourceResponse(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errStoreSourceToken):
		http.Error(w, "workload identity required", http.StatusUnauthorized)
	case errors.Is(err, errStoreSourceWorkload):
		http.Error(w, "workflow not allowed", http.StatusForbidden)
	case errors.Is(err, errStoreSourceMissing):
		http.Error(w, "approved source unavailable", http.StatusNotFound)
	case errors.Is(err, errStoreSourcePending):
		w.Header().Set("Retry-After", "2")
		http.Error(w, "workflow run pending registration", http.StatusConflict)
	default:
		http.Error(w, "source unavailable", http.StatusServiceUnavailable)
	}
}

// A standalone, read-only workload endpoint. It never uses an owner session
// or a CLI token and is not mounted without explicit verified configuration.
func storeSourceHTTP(db *sql.DB, workload storeSourceWorkload) http.Handler {
	busy := make(chan struct{}, 1)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		review, reviewOK := parseStoreSourceID(r.PathValue("review"))
		game, hash := r.PathValue("game"), r.PathValue("source_sha512")
		if !reviewOK || !projectID.MatchString(game) || !buildHash.MatchString(hash) || r.URL.RawQuery != "" {
			storeSourceResponse(w, errStoreSourceMissing)
			return
		}
		auth := r.Header.Values("Authorization")
		if r.Header.Get("Cookie") != "" || r.Header.Get("Origin") != "" ||
			len(auth) != 1 || !strings.HasPrefix(auth[0], "Bearer ") || len(auth[0]) > 8192 || strings.Count(auth[0], ".") != 2 {
			storeSourceResponse(w, errStoreSourceToken)
			return
		}
		select {
		case busy <- struct{}{}:
			defer func() { <-busy }()
		default:
			w.Header().Set("Retry-After", "2")
			http.Error(w, "source busy", http.StatusTooManyRequests)
			return
		}
		authCtx, stopAuth := context.WithTimeout(r.Context(), 5*time.Second)
		run, err := workload.authenticate(authCtx, strings.TrimPrefix(auth[0], "Bearer "))
		stopAuth()
		if err != nil {
			storeSourceResponse(w, err)
			return
		}
		reusable := workload.reusableSHA != ""
		if reusable && !storeLargePublishingReady() {
			storeSourceResponse(w, errStoreSourceMissing)
			return
		}
		ctx, cancel := extendLargeBuildDeadline(w, r)
		defer cancel()
		size, err := approvedStoreSource(ctx, db, review, game, hash, run, reusable)
		if err != nil {
			storeSourceResponse(w, err)
			return
		}
		file, clean, err := verifiedLargeBuild(ctx, db, game, hash, size)
		defer clean()
		if err != nil {
			http.Error(w, "source failed verification", http.StatusBadGateway)
			return
		}
		// Revocation/retry may occur while reading the object. Revalidate
		// approval and expiry before exposing response headers or bytes.
		again, err := approvedStoreSource(ctx, db, review, game, hash, run, reusable)
		if err != nil {
			storeSourceResponse(w, err)
			return
		}
		if again != size {
			http.Error(w, "source failed verification", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		_, _ = io.Copy(w, file)
	})
}
