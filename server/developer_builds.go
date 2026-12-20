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
	"strings"
	"time"
)

// GitHub's maximum size for a regular file in the build repository.
const githubFileLimit = 100 << 20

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

func developerBuilds(db *sql.DB, slots chan struct{}) http.Handler {
	return developerBuildsWithStore(db, slots, privateBuildStore())
}

func developerBuildsWithStore(db *sql.DB, slots chan struct{}, store githubBuilds) http.Handler {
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
		if !upload {
			var owns bool
			err := db.QueryRowContext(ctx, `SELECT b.bytes,p.owner_id=$3 FROM developer_builds b
 JOIN developer_projects p ON p.game=b.project WHERE b.project=$1 AND b.sha512=$2`, game, hash, uid).Scan(&size, &owns)
			if err != nil {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			if size > githubFileLimit && !owns {
				http.NotFound(w, r)
				return
			}
		}
		limit := largeBuildUploadLimit()
		maybeLarge := upload && limit > githubFileLimit && (r.ContentLength < 0 || r.ContentLength > githubFileLimit)
		if store.client == nil && !maybeLarge && (upload || size <= githubFileLimit) {
			http.Error(w, "private GitHub build storage is not configured", http.StatusServiceUnavailable)
			return
		}
		budget := slots
		longTransfer := maybeLarge || !upload && size > githubFileLimit
		if longTransfer {
			budget = largeSlot // do not block legacy builds behind a slow preview transfer
		}
		select {
		case budget <- struct{}{}:
			defer func() { <-budget }()
		default:
			http.Error(w, "build storage busy; retry shortly", http.StatusTooManyRequests)
			return
		}
		if longTransfer {
			var cancel context.CancelFunc
			ctx, cancel = extendLargeBuildDeadline(w, r)
			defer cancel()
		}

		if !upload {
			if size > githubFileLimit {
				serveLargeBuild(ctx, w, r, db, uid, game, hash, size)
				return
			}
			blob, err := store.fetch(ctx, "/contents/builds/"+game+"/"+hash+".arc", githubFileLimit)
			if err != nil || fmt.Sprintf("%x", sha512.Sum512(blob)) != hash {
				http.Error(w, "build unavailable", http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="`+game+`.arc"`)
			w.Write(blob)
			return
		}
		var blob, sidecar []byte
		var stage *os.File
		if maybeLarge {
			length := r.ContentLength
			if achievementUpload {
				sidecar, length, err = readAchievementBuildHeader(r.Body, length)
			}
			if err == nil {
				var clean func()
				stage, size, hash, clean, err = stageBuild(r.Body, length, limit)
				defer clean()
			}
			if err == nil {
				var unmap func()
				blob, unmap, err = mapStagedBuild(stage, size)
				defer unmap()
			}
		} else if achievementUpload {
			sidecar, blob, err = readAchievementBuild(r.Body, r.ContentLength)
		} else {
			blob, err = readBuild(r.Body, r.ContentLength, githubFileLimit)
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, fmt.Sprintf("Native .arc uploads accept packages up to %d MiB", limit>>20), http.StatusRequestEntityTooLarge)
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
		large := size > githubFileLimit
		if large && (!allowedLargeBuild(pkg, size) || pkg.policy != 0) {
			http.Error(w, "Private large builds require file-backed resources and cannot use Sessions yet", http.StatusUnprocessableEntity)
			return
		}
		if !large && store.client == nil {
			http.Error(w, "private GitHub build storage is not configured", http.StatusServiceUnavailable)
			return
		}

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
		if stage == nil {
			hash = fmt.Sprintf("%x", sha512.Sum512(blob))
		}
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
		if large {
			// A browser download only: never issue a permit or a Testers/Store
			// release for an artifact their transport cannot currently fetch.
			err = recordDeveloperBuildPayload(ctx, db, uid, update, declarations, func(tx *sql.Tx) error {
				if err := saveLargeBuild(ctx, tx, uid, game, hash, size, stage); err != nil {
					return err
				}
				return largeBuildAccountStillActive(ctx, tx, r, uid)
			})
		} else {
			testSeed, seedErr := testSigningSeed()
			if seedErr != nil {
				http.Error(w, "test signing unavailable", http.StatusServiceUnavailable)
				return
			}
			if err := store.put(ctx, "/contents/builds/"+game+"/"+hash+".arc", blob); err != nil {
				http.Error(w, "GitHub could not store the build; retry shortly", http.StatusBadGateway)
				return
			}
			permit, signedAt, expiresAt, signErr := issueTestPermit(testSeed, game, hash, time.Now())
			if signErr != nil {
				http.Error(w, "test signing unavailable", http.StatusServiceUnavailable)
				return
			}
			update[8], update[9], update[10] = permit, signedAt, expiresAt
			err = recordDeveloperBuild(ctx, db, uid, update, declarations, private...)
		}
		if errors.Is(err, errLargeBuildSession) {
			http.Error(w, "sign in to Arclet ID", http.StatusUnauthorized)
			return
		}
		if errors.Is(err, errLargeBuildQuota) {
			http.Error(w, err.Error(), http.StatusInsufficientStorage)
			return
		}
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
