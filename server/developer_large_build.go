package main

import (
	"context"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"
)

const (
	largeBuildLimit       = 128 << 20
	largeBuildChunk       = 256 << 10
	largeBuildGlobalQuota = 2 << 30
	largeBuildOwnerQuota  = 512 << 20
	largeBuildTransfer    = 8 * time.Minute
)

var (
	errLargeBuildQuota   = errors.New("private large build storage quota reached")
	errLargeBuildCorrupt = errors.New("private large build failed its size or digest check")
)

func largeBuildUploadLimit() int64 {
	if os.Getenv("ARCLET_PRIVATE_LARGE_BUILDS") == "1" && largeBuildMappingSupported {
		return largeBuildLimit
	}
	return githubFileLimit
}

func extendLargeBuildDeadline(w http.ResponseWriter, r *http.Request) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(r.Context(), largeBuildTransfer)
	deadline, _ := ctx.Deadline()
	c := http.NewResponseController(w)
	_ = c.SetReadDeadline(deadline)
	_ = c.SetWriteDeadline(deadline)
	return ctx, cancel
}

func stageBuild(body io.Reader, declared, max int64) (*os.File, int64, string, func(), error) {
	noOp := func() {}
	if declared > max {
		return nil, 0, "", noOp, &http.MaxBytesError{Limit: max}
	}
	f, err := os.CreateTemp("", "arclet-build-*")
	if err != nil {
		return nil, 0, "", noOp, err
	}
	// The file is never exposed by the web root and is removed even on error.
	clean := func() { f.Close(); os.Remove(f.Name()) }
	h := sha512.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, max+1))
	if n > max {
		err = &http.MaxBytesError{Limit: max}
	}
	if err == nil && (n == 0 || declared >= 0 && n != declared) {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		clean()
		return nil, 0, "", noOp, err
	}
	return f, n, hex.EncodeToString(h.Sum(nil)), clean, nil
}

func allowedLargeBuild(p developerPackage, size int64) bool {
	// Bytes above the legacy ceiling must be file-backed resources rather
	// than mapped code/data or padding. Actual RAM limits remain in firmware.
	var resourceBytes int64
	for _, target := range p.inspection.Targets {
		if target.Layout != "streamed_resources" || target.ResourceBytes == 0 {
			return false
		}
		resourceBytes += int64(target.ResourceBytes)
	}
	return len(p.inspection.Targets) > 0 && resourceBytes >= size-githubFileLimit
}

type buildAccessQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

var errLargeBuildSession = errors.New("build owner session is no longer authorized")

// Revalidate the credential after a potentially lengthy transfer. Existing
// owner locking in recordDeveloperBuildPayload independently prevents writes
// to a project moved to another account. Do not retain tokens in storage.
func largeBuildAccountStillActive(ctx context.Context, db buildAccessQuery, r *http.Request, owner int64) error {
	var active bool
	var err error
	if token := cliBearer(r); r.Method == "POST" && token != "" {
		err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM developer_cli_tokens
 WHERE digest=$1 AND account_id=$2 AND expires>statement_timestamp())`, digest(token), owner).Scan(&active)
	} else {
		cookie, cookieErr := r.Cookie(cookieName)
		if cookieErr != nil {
			return errLargeBuildSession
		}
		err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM sessions
 WHERE digest=$1 AND account_id=$2 AND device IS NULL AND expires>statement_timestamp())`, digest(cookie.Value), owner).Scan(&active)
	}
	if err != nil {
		return err
	}
	if !active {
		return errLargeBuildSession
	}
	return nil
}

func saveLargeBuild(ctx context.Context, tx *sql.Tx, owner int64, game, hash string, length int64, f *os.File) error {
	// One serial quota gate, after the upload, makes aggregate limits correct
	// across replicas. The pending metadata row is visible to this transaction.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('arclet:developer:large-builds'), 1)`); err != nil {
		return err
	}
	var total, owned int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(sum(b.bytes),0),
 COALESCE(sum(b.bytes) FILTER (WHERE p.owner_id=$1),0)
 FROM developer_builds b JOIN developer_projects p ON p.game=b.project WHERE b.bytes>$2`, owner, githubFileLimit).Scan(&total, &owned); err != nil {
		return err
	}
	if total > largeBuildGlobalQuota || owned > largeBuildOwnerQuota {
		return errLargeBuildQuota
	}
	buf := make([]byte, largeBuildChunk)
	for remaining, part := length, 0; remaining > 0; part++ {
		n := int(min(remaining, largeBuildChunk))
		if _, err := io.ReadFull(f, buf[:n]); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO developer_large_build_chunks(project,sha512,part,data)
 VALUES($1,$2,$3,$4)`, game, hash, part, buf[:n]); err != nil {
			return err
		}
		remaining -= int64(n)
	}
	return nil
}

// Read back and verify the full object on disk before emitting any response
// body (including the status). Chunk/order/size errors fail closed.
func verifiedLargeBuild(ctx context.Context, db *sql.DB, game, hash string, length int64) (*os.File, func(), error) {
	noOp := func() {}
	if length <= githubFileLimit || length > largeBuildLimit {
		return nil, noOp, errLargeBuildCorrupt
	}
	f, err := os.CreateTemp("", "arclet-build-out-*")
	if err != nil {
		return nil, noOp, err
	}
	clean := func() { f.Close(); os.Remove(f.Name()) }
	retain := false
	defer func() {
		if !retain {
			clean()
		}
	}()
	rows, err := db.QueryContext(ctx, `SELECT part,data FROM developer_large_build_chunks
 WHERE project=$1 AND sha512=$2 ORDER BY part`, game, hash)
	if err != nil {
		return nil, noOp, err
	}
	defer rows.Close()
	h := sha512.New()
	dest := io.MultiWriter(f, h)
	remaining, part := length, 0
	for rows.Next() {
		var got int
		var b []byte
		if err := rows.Scan(&got, &b); err != nil {
			return nil, noOp, err
		}
		if remaining <= 0 || got != part || int64(len(b)) != min(remaining, largeBuildChunk) {
			return nil, noOp, errLargeBuildCorrupt
		}
		if _, err := dest.Write(b); err != nil {
			return nil, noOp, err
		}
		remaining -= int64(len(b))
		part++
	}
	if err := rows.Err(); err != nil {
		return nil, noOp, err
	}
	if remaining != 0 || hex.EncodeToString(h.Sum(nil)) != hash {
		return nil, noOp, errLargeBuildCorrupt
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, noOp, err
	}
	retain = true
	return f, clean, nil
}

func serveLargeBuild(ctx context.Context, w http.ResponseWriter, r *http.Request, db *sql.DB, owner int64, game, hash string, length int64) {
	f, clean, err := verifiedLargeBuild(ctx, db, game, hash, length)
	defer clean()
	if err != nil {
		http.Error(w, "build unavailable", http.StatusBadGateway)
		return
	}
	// Authorization may change during staging the object; check once more.
	if err := largeBuildAccountStillActive(ctx, db, r, owner); err != nil {
		http.Error(w, "build unavailable", http.StatusUnauthorized)
		return
	}
	var owns bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM developer_projects
 WHERE game=$1 AND owner_id=$2)`, game, owner).Scan(&owns); err != nil || !owns {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+game+`.arc"`)
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	_, _ = io.Copy(w, f)
}
