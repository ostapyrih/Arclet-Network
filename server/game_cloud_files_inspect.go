package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

// The deployment supplies an absolute path to a trusted content filter that
// reads a single file on stdin and exits zero only after accepting the full
// input. No player-controlled arguments, paths or environment reach it.
func configuredCloudFilesInspect() (clouddata.Inspect, error) {
	path := os.Getenv("ARCLET_GAME_CLOUD_FILES_INSPECTOR")
	if path == "" {
		return inspectCloudGameAsset, nil
	}
	st, e := os.Stat(path)
	if e != nil || !filepath.IsAbs(path) || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 || st.Mode().Perm()&0022 != 0 {
		return nil, errors.New("Cloud Files requires an absolute, executable, trusted content filter")
	}
	return func(ctx context.Context, r io.Reader) error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, path)
		cmd.Env = []string{"LANG=C", "PATH=/usr/bin:/bin"}
		cmd.Stdin = r
		cmd.WaitDelay = time.Second
		return cmd.Run()
	}, nil
}

// cloudFilesStorage opens the directory for the contents of player files, or
// returns nil when the deployment has not named one.
func cloudFilesStorage(part string) (*clouddata.Blobs, error) {
	dir := os.Getenv("ARCLET_FILES_DIR")
	if dir == "" {
		return nil, nil
	}
	return clouddata.OpenBlobs(filepath.Join(dir, part))
}

func sweepCloudFiles(db *sql.DB, blobs *clouddata.Blobs) {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		if e := blobs.Sweep(ctx, db); e != nil {
			log.Print("Cloud Files cleanup: ", e)
		}
		cancel()
		time.Sleep(6 * time.Hour)
	}
}

// The stock policy accepts opaque game data and common inert game asset types,
// not active browser documents. This is a content policy, not antivirus.
// Storage rechecks the digest and applies collection-specific rules separately.
// Downloads are binary attachments on the authenticated non-browser route.
func inspectCloudGameAsset(ctx context.Context, r io.Reader) error {
	var prefix [512]byte
	n, e := io.ReadFull(r, prefix[:])
	if n == 0 || e != nil && !errors.Is(e, io.ErrUnexpectedEOF) {
		return errors.New("unreadable file content")
	}
	typ, _, e := mime.ParseMediaType(http.DetectContentType(prefix[:n]))
	if e != nil {
		return e
	}
	switch typ {
	case "application/octet-stream", "text/plain", "image/png", "image/jpeg", "image/gif", "image/webp", "audio/wave", "audio/mpeg", "application/ogg":
		_, e := io.Copy(io.Discard, r)
		if e != nil {
			return e
		}
		return ctx.Err()
	default:
		return errors.New("unsupported game asset media")
	}
}
