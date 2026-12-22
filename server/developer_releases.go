package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

const (
	sourceContent = "application/vnd.arclet.source"
	// Shared private storage. Checked before a body is read, not after.
	sourceStorageBytes = 2 << 30
	sourceProjectBytes = 256 << 20
)

// Every release is built for every console architecture.
var releaseTargets = []string{"esp32", "esp32s3"}

// releaseUploader accepts a website session or the revocable CLI token.
func releaseUploader(w http.ResponseWriter, r *http.Request, db *sql.DB) (int64, bool) {
	if r.Header.Get("Authorization") == "" {
		return developerAccount(w, r, db)
	}
	w.Header().Set("Cache-Control", "no-store")
	token := cliBearer(r)
	if token == "" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "invalid CLI authorization", http.StatusUnauthorized)
		return 0, false
	}
	var uid int64
	err := db.QueryRowContext(r.Context(), `SELECT account_id FROM developer_cli_tokens
	 WHERE digest=$1 AND expires>now()`, digest(token)).Scan(&uid)
	if err == sql.ErrNoRows {
		http.Error(w, "CLI session expired or revoked; run arclet login", http.StatusUnauthorized)
		return 0, false
	}
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return 0, false
	}
	return uid, true
}

const releaseStatusSQL = `SELECT json_build_object('game',r.project,'version',r.version,'source_digest',r.source_digest,
 'source_bytes',r.source_bytes,'sdk',r.sdk,'created_at',r.created_at,'targets',(SELECT json_agg(json_strip_nulls(json_build_object(
  'target',t.target,'status',t.status,'attempt',t.attempt,
  'waited',CASE WHEN t.status IN ('queued','building') THEN extract(epoch FROM now()-t.changed_at)::int END,'error',nullif(t.error,''),'compiler',nullif(t.compiler,''),
  'sha512',t.sha512,'bytes',b.bytes)) ORDER BY t.target)
  FROM developer_release_targets t LEFT JOIN developer_builds b ON b.project=t.project AND b.sha512=t.sha512
  WHERE t.project=r.project AND t.version=r.version))
 FROM developer_releases r WHERE r.project=$1 AND r.version=$2`

func sendRelease(w http.ResponseWriter, r *http.Request, db *sql.DB, game string, version, status int) {
	var raw json.RawMessage
	err := db.QueryRowContext(r.Context(), releaseStatusSQL, game, version).Scan(&raw)
	if err == sql.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(raw)
}

// developerReleases accepts .arcb sources, reports each target and retries failed ones.
func developerReleases(db *sql.DB, slots chan struct{}, store githubBuilds, wake func()) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, ok := releaseUploader(w, r, db)
		if !ok {
			return
		}
		game := r.PathValue("game")
		var owned bool
		var used, total int64
		err := db.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT FROM developer_projects WHERE game=$1 AND owner_id=$2),
		 coalesce(sum(source_bytes) FILTER (WHERE project=$1),0),coalesce(sum(source_bytes),0) FROM developer_releases`, game, uid).Scan(&owned, &used, &total)
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if !owned {
			http.NotFound(w, r)
			return
		}
		if text := r.PathValue("version"); text != "" {
			version, ok := packVersion(text)
			if !ok {
				http.NotFound(w, r)
				return
			}
			if r.Method == http.MethodPost {
				_, err := db.ExecContext(r.Context(), `UPDATE developer_release_targets
				 SET status='queued',attempt=attempt+1,error='',changed_at=now() WHERE project=$1 AND version=$2 AND status='failed'`, game, version)
				if err != nil {
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
					return
				}
				wake()
			}
			sendRelease(w, r, db, game, version, http.StatusOK)
			return
		}
		if r.Header.Get("Content-Type") != sourceContent {
			http.Error(w, "Upload the game's .arcb source package. Finished .arc files are not accepted.", http.StatusUnsupportedMediaType)
			return
		}
		if !store.buildStorageReady() {
			http.Error(w, "private build storage is not configured", http.StatusServiceUnavailable)
			return
		}
		if r.ContentLength < 0 {
			http.Error(w, "missing upload size", http.StatusLengthRequired)
			return
		}
		if r.ContentLength > sourceBlobLimit {
			http.Error(w, fmt.Sprintf("Game sources are limited to %d MiB", sourceMaxBytes>>20), http.StatusRequestEntityTooLarge)
			return
		}
		if used+r.ContentLength > sourceProjectBytes || total+r.ContentLength > sourceStorageBytes {
			http.Error(w, "Private source storage is full; contact Arclet support.", http.StatusInsufficientStorage)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "build storage busy; retry shortly", http.StatusTooManyRequests)
			return
		}
		blob, err := readBuild(r.Body, r.ContentLength, sourceBlobLimit)
		if err != nil {
			http.Error(w, "Could not read the uploaded package", http.StatusBadRequest)
			return
		}
		pkg, err := readSourcePackage(blob)
		if err == nil && pkg.Game != game {
			err = sourceError("The Game ID in game.json does not match this project.")
		}
		if err == nil && !acceptedGameSDK(pkg.SDK) {
			err = currentGameSDKRequired
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		status := http.StatusOK
		known, err := knownRelease(r.Context(), db, pkg)
		if err == nil && !known {
			if err = store.put(r.Context(), sourcePath(game, pkg.Digest), blob); err != nil {
				http.Error(w, "Could not store the private sources; retry shortly", http.StatusBadGateway)
				return
			}
			status = http.StatusCreated
			err = recordRelease(r.Context(), db, uid, pkg, len(blob))
		}
		if errors.Is(err, errReleaseConflict) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		if err != nil {
			http.Error(w, "could not record the release; retry shortly", http.StatusServiceUnavailable)
			return
		}
		wake()
		sendRelease(w, r, db, game, pkg.Version, status)
	})
}

type rowQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func knownRelease(ctx context.Context, db rowQueryer, pkg sourcePackage) (bool, error) {
	var recorded string
	err := db.QueryRowContext(ctx, `SELECT source_digest FROM developer_releases WHERE project=$1 AND version=$2`, pkg.Game, pkg.Version).Scan(&recorded)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err == nil && recorded != pkg.Digest {
		err = errReleaseConflict
	}
	return err == nil, err
}

func recordRelease(ctx context.Context, db *sql.DB, uid int64, pkg sourcePackage, size int) error {
	declarations, err := json.Marshal(pkg.Declarations)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Recheck ownership after the external upload; this also serializes uploads.
	var owned bool
	if err = tx.QueryRowContext(ctx, `SELECT true FROM developer_projects WHERE game=$1 AND owner_id=$2 FOR UPDATE`, pkg.Game, uid).Scan(&owned); err != nil {
		return err
	}
	if known, err := knownRelease(ctx, tx, pkg); err != nil || known {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO developer_releases(project,version,source_digest,source_bytes,sdk,declarations)
	 VALUES($1,$2,$3,$4,$5,$6::jsonb)`, pkg.Game, pkg.Version, pkg.Digest, size, pkg.SDK, string(declarations)); err != nil {
		return err
	}
	for _, target := range releaseTargets {
		if _, err = tx.ExecContext(ctx, `INSERT INTO developer_release_targets(project,version,target) VALUES($1,$2,$3)`, pkg.Game, pkg.Version, target); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func sourcePath(game, digest string) string {
	return "/contents/sources/" + game + "/" + digest + ".arcb"
}

// developerBuildDownload serves the exact server-built bytes for USB and Studio.
func developerBuildDownload(db *sql.DB, slots chan struct{}, store githubBuilds) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, ok := releaseUploader(w, r, db)
		if !ok {
			return
		}
		game, hash := r.PathValue("game"), r.PathValue("hash")
		if !projectID.MatchString(game) || !buildHash.MatchString(hash) {
			http.NotFound(w, r)
			return
		}
		var size int64
		err := db.QueryRowContext(r.Context(), `SELECT bytes FROM developer_builds WHERE project=$1 AND sha512=$3 AND `+testAccess, game, uid, hash).Scan(&size)
		if err == sql.ErrNoRows {
			http.NotFound(w, r)
			return
		}
		if err != nil || !store.buildStorageReady() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "build storage busy; retry shortly", http.StatusTooManyRequests)
			return
		}
		blob, err := store.fetchBuild(r.Context(), game, hash, size)
		if err != nil {
			http.Error(w, "build unavailable", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+game+`.arc"`)
		w.Write(blob)
	})
}

// How long a dispatched worker run may stay silent before the author may retry.
const releaseBuildTimeout = 45 * time.Minute
