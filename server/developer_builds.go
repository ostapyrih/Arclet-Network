package main

import (
	"bytes"
	"context"
	"crypto/sha512"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// GitHub Contents' maximum file size, not an Arclet product upload constant.
const githubFileLimit = 100 << 20

// Independent, memory/parser safety ceiling for a complete native package.
// A provider can raise its limit to this tested capacity without UI changes.
const nativeBuildParserMaxBytes = 128 << 20

// Only this capability describes today's upload backend to a caller. File
// locations remain provider-specific rather than being part of the HTTP API.
type nativeBuildStorage interface {
	nativeUploadMaxBytes() int64
	buildStorageReady() bool
	putNativeBuild(context.Context, string, string, []byte) error
	fetchNativeBuild(context.Context, string, string, int64) ([]byte, error)
}

func effectiveNativeUploadLimit(store nativeBuildStorage) int64 {
	if store == nil || !store.buildStorageReady() {
		return 0
	}
	return max(0, min(store.nativeUploadMaxBytes(), nativeBuildParserMaxBytes))
}

func activeNativeBuildStorage() nativeBuildStorage { return privateBuildStore() }

// Read-only compatibility: provenance, not package size, identifies data
// retained from the retired PostgreSQL upload path. Alias b belongs to builds.
const legacyBuildArchive = `EXISTS(SELECT FROM developer_large_build_chunks legacy WHERE legacy.project=b.project AND legacy.sha512=b.sha512)`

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

func inspectNewBuildUpload(game string, blob []byte) (developerPackage, error) {
	return inspectNewBuildUploadContext(context.Background(), game, blob)
}

func inspectNewBuildUploadContext(ctx context.Context, game string, blob []byte) (developerPackage, error) {
	pkg, err := inspectDeveloperPackage(game, blob)
	if err != nil {
		var compatibilityErr buildCompatibilityError
		if errors.As(err, &compatibilityErr) {
			return pkg, err
		}
		return pkg, errors.New("Invalid game package or Game ID does not match.")
	}
	if pkg.compatibility == nil {
		return pkg, missingCompatibility
	}
	if !acceptedGameSDK(pkg.compatibility.SDKVersion) {
		return pkg, currentGameSDKRequired
	}
	if pkg.version == 0 {
		return pkg, errors.New("Missing game version. Set a nonzero version in game.json, rebuild and upload again.")
	}
	pkg.inspection, err = inspectUploadedPackage(ctx, blob, pkg)
	return pkg, err
}

func (g githubBuilds) nativeUploadMaxBytes() int64 { return githubFileLimit }
func (g githubBuilds) buildStorageReady() bool     { return g.client != nil }
func (g githubBuilds) putNativeBuild(ctx context.Context, game, hash string, blob []byte) error {
	return g.put(ctx, "/contents/builds/"+game+"/"+hash+".arc", blob)
}
func (g githubBuilds) fetchNativeBuild(ctx context.Context, game, hash string, n int64) ([]byte, error) {
	return g.fetch(ctx, "/contents/builds/"+game+"/"+hash+".arc", n)
}

func developerBuildsWithStore(db *sql.DB, slots chan struct{}, store nativeBuildStorage) http.Handler {
	limit := effectiveNativeUploadLimit(store)
	largeSlot := make(chan struct{}, 1)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var uid int64
		if r.Method == http.MethodPost && r.Header.Get("Authorization") != "" {
			w.Header().Set("Cache-Control", "no-store")
			token := cliBearer(r)
			if token == "" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				http.Error(w, "invalid CLI authorization", http.StatusUnauthorized)
				return
			}
			err := db.QueryRowContext(r.Context(), `SELECT account_id FROM developer_cli_tokens
			 WHERE digest=$1 AND expires>now()`, digest(token)).Scan(&uid)
			if err == sql.ErrNoRows {
				http.Error(w, "CLI session expired or revoked; run arclet login", http.StatusUnauthorized)
				return
			}
			if err != nil {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
		} else {
			var ok bool
			uid, ok = developerAccount(w, r, db)
			if !ok {
				return
			}
		}
		game, hash := r.PathValue("game"), r.PathValue("hash")
		if !projectID.MatchString(game) || hash != "" && !buildHash.MatchString(hash) {
			http.NotFound(w, r)
			return
		}
		upload := r.Method == http.MethodPost
		achievementUpload := r.Header.Get("Content-Type") == awardBuildContent
		if upload && !achievementUpload && r.Header.Get("Content-Type") != "application/octet-stream" {
			http.Error(w, "expected an .arc package", http.StatusUnsupportedMediaType)
			return
		}
		ctx := r.Context()
		var allowed bool
		var err error
		if upload {
			err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM developer_projects WHERE game=$1 AND owner_id=$2)`,
				game, uid).Scan(&allowed)
		} else {
			err = db.QueryRowContext(ctx, `SELECT `+testAccess, game, uid, hash).Scan(&allowed)
		}
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if !allowed {
			http.NotFound(w, r)
			return
		}
		var size int64
		var legacy bool
		if !upload {
			var owns bool
			err = db.QueryRowContext(ctx, `SELECT b.bytes,p.owner_id=$3,`+legacyBuildArchive+` FROM developer_builds b
 JOIN developer_projects p ON p.game=b.project WHERE b.project=$1 AND b.sha512=$2`, game, hash, uid).Scan(&size, &owns, &legacy)
			if err != nil {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			if legacy && !owns {
				http.NotFound(w, r)
				return
			}
		}
		if !legacy && (!store.buildStorageReady() || upload && limit <= 0) {
			http.Error(w, "private build storage is not configured", http.StatusServiceUnavailable)
			return
		}
		if upload {
			w.Header().Set("X-Arclet-Native-Upload-Bytes", strconv.FormatInt(limit, 10))
		}
		budget := slots
		if legacy {
			budget = largeSlot
		}
		select {
		case budget <- struct{}{}:
			defer func() { <-budget }()
		default:
			http.Error(w, "build storage busy; retry shortly", http.StatusTooManyRequests)
			return
		}
		if legacy {
			ctx, cancel := extendLargeBuildDeadline(w, r)
			defer cancel()
			serveLargeBuild(ctx, w, r, db, uid, game, hash, size)
			return
		}

		if !upload {
			// Use the original bounded package length for existing downloads,
			// not a new provider's current write capability.
			if size <= 0 || size > nativeBuildParserMaxBytes {
				http.Error(w, "build unavailable", http.StatusBadGateway)
				return
			}
			blob, err := store.fetchNativeBuild(ctx, game, hash, size)
			if err != nil || int64(len(blob)) != size || fmt.Sprintf("%x", sha512.Sum512(blob)) != hash {
				http.Error(w, "build unavailable", http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="`+game+`.arc"`)
			w.Write(blob)
			return
		}
		var blob, sidecar []byte
		if achievementUpload {
			sidecar, blob, err = readAchievementBuild(r.Body, r.ContentLength, limit)
		} else {
			blob, err = readBuild(r.Body, r.ContentLength, limit)
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, fmt.Sprintf("Native .arc uploads accept packages up to %.6g MiB (%d bytes)", float64(limit)/(1<<20), limit), http.StatusRequestEntityTooLarge)
			return
		}
		if err != nil {
			http.Error(w, "Could not read the uploaded package", http.StatusBadRequest)
			return
		}
		pkg, err := inspectNewBuildUploadContext(ctx, game, blob)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		size = int64(len(blob))

		compatibility, err := json.Marshal(pkg.compatibility)
		if err != nil {
			http.Error(w, "could not encode build compatibility", http.StatusInternalServerError)
			return
		}
		inspection, err := json.Marshal(pkg.inspection)
		if err != nil {
			http.Error(w, "could not encode package inspection", http.StatusInternalServerError)
			return
		}
		hash = fmt.Sprintf("%x", sha512.Sum512(blob))
		private, err := compileUploadServiceBuilds(game, hash, pkg, blob)
		if err != nil {
			http.Error(w, "Invalid multiplayer server module in build", http.StatusUnprocessableEntity)
			return
		}
		var declarations []byte
		if achievementUpload {
			declarations, err = validateReleaseDeclaration(sidecar, game, hash, pkg.version)
			if err != nil {
				http.Error(w, err.Error(), http.StatusUnprocessableEntity)
				return
			}
		}
		update := []any{game, hash, pkg.version, size, pkg.arches, pkg.policy, string(compatibility), string(inspection), nil, nil, nil}
		testSeed, seedErr := testSigningSeed()
		if seedErr != nil {
			http.Error(w, "test signing unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := store.putNativeBuild(ctx, game, hash, blob); err != nil {
			http.Error(w, "Could not store the private build; retry shortly", http.StatusBadGateway)
			return
		}
		permit, signedAt, expiresAt, signErr := issueTestPermit(testSeed, game, hash, time.Now())
		if signErr != nil {
			http.Error(w, "test signing unavailable", http.StatusServiceUnavailable)
			return
		}
		update[8], update[9], update[10] = permit, signedAt, expiresAt
		err = recordDeveloperBuild(ctx, db, uid, update, declarations, private...)
		if errors.Is(err, errAchievementConflict) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		if err != nil {
			http.Error(w, "could not record build; retry shortly", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"sha512": hash, "version": pkg.version, "architectures": pkg.arches, "compatibility": pkg.compatibility, "package_inspection": pkg.inspection})
	})
}
