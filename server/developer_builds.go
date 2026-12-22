package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

// GitHub Contents' maximum file size, not an Arclet product upload constant.
const githubFileLimit = 100 << 20

// ARC offsets and installed package sizes are represented as unsigned 32-bit
// values. This is a format bound, not a product or provider byte quota.
const arcPackageMaxBytes int64 = 1<<32 - 1

var errBuildObjectMissing = errors.New("private build object not found")
var errBuildBytes = errors.New("private build bytes differ from their digest")

var githubRepo = regexp.MustCompile(`^[a-zA-Z0-9-]+/[a-zA-Z0-9_.-]+$`)

type githubBuilds struct {
	api, token string
	client     *http.Client
}

func (g githubBuilds) request(ctx context.Context, method, path, accept string, body io.Reader, length int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, g.api+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		req.ContentLength = length
	}
	return g.client.Do(req)
}

func (g githubBuilds) fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	resp, err := g.request(ctx, http.MethodGet, path, "application/vnd.github.raw+json", nil, 0)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errBuildObjectMissing
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub build download: %d", resp.StatusCode)
	}
	return readBuild(resp.Body, resp.ContentLength, limit)
}

func readBuild(r io.Reader, length, limit int64) ([]byte, error) {
	if length > limit {
		return nil, &http.MaxBytesError{Limit: limit}
	}
	if length >= 0 {
		blob := make([]byte, length)
		_, err := io.ReadFull(r, blob)
		return blob, err
	}
	blob, err := io.ReadAll(io.LimitReader(r, limit+1))
	if int64(len(blob)) > limit {
		return nil, &http.MaxBytesError{Limit: limit}
	}
	return blob, err
}

func (g githubBuilds) put(ctx context.Context, path string, blob []byte) error {
	repo, err := g.request(ctx, http.MethodGet, "", "application/vnd.github+json", nil, 0)
	if err != nil {
		return err
	}
	var metadata struct{ Private bool }
	err = json.NewDecoder(io.LimitReader(repo.Body, 65536)).Decode(&metadata)
	repo.Body.Close()
	if repo.StatusCode != http.StatusOK || err != nil || !metadata.Private {
		return fmt.Errorf("GitHub build repository must be private")
	}
	const prefix = `{"message":"Store private Arclet build","content":"`
	const suffix = `"}`
	encoded, writer := io.Pipe()
	defer encoded.Close()
	go func() {
		encoder := base64.NewEncoder(base64.StdEncoding, writer)
		_, err := encoder.Write(blob)
		if err == nil {
			err = encoder.Close()
		}
		writer.CloseWithError(err)
	}()
	body := io.MultiReader(strings.NewReader(prefix), encoded, strings.NewReader(suffix))
	length := len(prefix) + base64.StdEncoding.EncodedLen(len(blob)) + len(suffix)
	resp, err := g.request(ctx, http.MethodPut, path, "application/vnd.github+json", body, int64(length))
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusCreated {
		return nil
	}
	if resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusUnprocessableEntity {
		existing, err := g.fetch(ctx, path, int64(len(blob)))
		if err == nil && bytes.Equal(existing, blob) {
			return nil
		}
	}
	return fmt.Errorf("GitHub build upload: %d", resp.StatusCode)
}

func privateBuildStore() githubBuilds {
	repo, token := os.Getenv("DEVELOPER_BUILD_REPO"), os.Getenv("DEVELOPER_BUILD_TOKEN")
	if !githubRepo.MatchString(repo) || token == "" {
		return githubBuilds{}
	}
	return githubBuilds{api: "https://api.github.com/repos/" + repo, token: token,
		client: &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}}
}

func developerAccount(w http.ResponseWriter, r *http.Request, db *sql.DB) (int64, bool) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return 0, false
	}
	c, err := r.Cookie(cookieName)
	if err != nil || !keyRE.MatchString(c.Value) {
		http.Error(w, "sign in to Arclet ID", http.StatusUnauthorized)
		return 0, false
	}
	var uid int64
	err = db.QueryRowContext(r.Context(), `SELECT account_id FROM sessions WHERE digest=$1 AND device IS NULL AND expires>now()`,
		digest(c.Value)).Scan(&uid)
	if err == sql.ErrNoRows {
		http.Error(w, "sign in to Arclet ID", http.StatusUnauthorized)
		return 0, false
	}
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return 0, false
	}
	return uid, true
}

// inspectBuiltPackage applies the full admission policy to one exact binary
// and to the server module built with it (nil without server code).
func inspectBuiltPackage(ctx context.Context, game string, blob, module []byte) (developerPackage, error) {
	pkg, err := inspectDeveloperPackage(game, blob)
	if err != nil {
		var compatibilityErr buildCompatibilityError
		if errors.As(err, &compatibilityErr) {
			return pkg, err
		}
		return pkg, buildCompatibilityError("Invalid game package or Game ID does not match.")
	}
	if pkg.compatibility == nil {
		return pkg, missingCompatibility
	}
	if !acceptedGameSDK(pkg.compatibility.SDKVersion) {
		return pkg, currentGameSDKRequired
	}
	if pkg.version == 0 {
		return pkg, buildCompatibilityError("Missing game version.")
	}
	pkg.inspection, err = inspectUploadedPackage(ctx, blob, module, pkg)
	return pkg, err
}

func (g githubBuilds) buildStorageReady() bool { return g.client != nil }

func (g githubBuilds) fetchBuild(ctx context.Context, game, hash string, size int64) ([]byte, error) {
	return g.fetchObject(ctx, "builds/"+game+"/"+hash+".arc", hash, size)
}

// fetchObject returns only bytes with the recorded size and digest.
func (g githubBuilds) fetchObject(ctx context.Context, path, hash string, size int64) ([]byte, error) {
	if size <= 0 || size > githubFileLimit {
		return nil, errBuildBytes
	}
	blob, err := g.fetch(ctx, "/contents/"+path, size)
	var tooLarge *http.MaxBytesError
	if err == nil && (int64(len(blob)) != size || hashHex(blob) != hash) || errors.As(err, &tooLarge) {
		return nil, errBuildBytes
	}
	return blob, err
}
