package clouddata

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/lib/pq"
)

const (
	// A file is written before its row is committed, so a young one may still
	// be waiting for that commit.
	blobGrace = 24 * time.Hour
	// Removed files stay this long, for a database restored from a backup.
	blobTrash = 14 * 24 * time.Hour
)

// Blobs keeps the contents of player files in a directory, one per revision.
// The database keeps everything else about them. Revisions are never edited:
// a replaced file is a new revision, and Sweep removes the old one later.
type Blobs struct{ dir string }

func OpenBlobs(dir string) (*Blobs, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("the files directory must be an absolute path")
	}
	if err := os.MkdirAll(filepath.Join(dir, "trash"), 0o700); err != nil {
		return nil, err
	}
	probe, err := os.CreateTemp(dir, "new-*")
	if err != nil {
		return nil, err
	}
	return &Blobs{dir}, errors.Join(probe.Close(), os.Remove(probe.Name()))
}

func (b *Blobs) path(rev int64) string {
	return filepath.Join(b.dir, fmt.Sprintf("%03d", rev%1000), strconv.FormatInt(rev, 10))
}

func (b *Blobs) trash(rev int64) string {
	return filepath.Join(b.dir, "trash", strconv.FormatInt(rev, 10))
}

// write returns only after the contents would survive a power failure.
func (b *Blobs) write(rev int64, src io.Reader) error {
	tmp, err := os.CreateTemp(b.dir, "new-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, src)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	dst := b.path(rev)
	if err = os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), dst); err != nil {
		return err
	}
	for _, dir := range []string{filepath.Dir(dst), b.dir} {
		if err = syncDir(dir); err != nil {
			return err
		}
	}
	return nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err = d.Sync(); errors.Is(err, fs.ErrPermission) || errors.Is(err, errors.ErrUnsupported) {
		return nil // Windows cannot sync a directory
	}
	return err
}

func (b *Blobs) open(rev int64) (*os.File, error) {
	f, err := os.Open(b.path(rev))
	if errors.Is(err, fs.ErrNotExist) {
		f, err = os.Open(b.trash(rev))
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrQuarantine
	}
	return f, err
}

func (b *Blobs) readAt(rev int64, part []byte, offset int64) (int, error) {
	f, err := b.open(rev)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	n, err := f.ReadAt(part, offset)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return n, err
}

// Import copies files that an earlier version stored inside the database. The
// rows stay where they are.
func (b *Blobs) Import(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT o.revision,o.sha256 FROM arclet_game_cloud.cd_objects o
 WHERE o.kind='files' AND EXISTS(SELECT FROM arclet_game_cloud.cd_local_blocks b WHERE b.revision=o.revision)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type object struct {
		rev int64
		sum []byte
	}
	var todo []object
	for rows.Next() {
		var o object
		if err = rows.Scan(&o.rev, &o.sum); err != nil {
			return err
		}
		if _, err = os.Stat(b.path(o.rev)); err != nil {
			todo = append(todo, o)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, o := range todo {
		var body []byte
		if err = db.QueryRowContext(ctx, `SELECT string_agg(payload,''::bytea ORDER BY ordinal)
 FROM arclet_game_cloud.cd_local_blocks WHERE revision=$1`, o.rev).Scan(&body); err != nil {
			return err
		}
		if sum := sha256.Sum256(body); !bytes.Equal(sum[:], o.sum) {
			return fmt.Errorf("stored file %d is damaged", o.rev)
		}
		if err = b.write(o.rev, bytes.NewReader(body)); err != nil {
			return err
		}
	}
	return nil
}

// Sweep moves files without a database row to the trash and empties old trash.
// Rows disappear in many ways, also with their account or game, so nothing
// else has to remember the contents.
func (b *Blobs) Sweep(ctx context.Context, db *sql.DB) error {
	now := time.Now()
	var revisions []int64
	err := filepath.WalkDir(b.dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		rev, parseErr := strconv.ParseInt(e.Name(), 10, 64)
		switch age := now.Sub(info.ModTime()); {
		case filepath.Dir(path) == filepath.Join(b.dir, "trash"):
			if age > blobTrash {
				return os.Remove(path)
			}
		case age < blobGrace:
		case filepath.Dir(path) == b.dir: // an interrupted write
			return os.Remove(path)
		case parseErr == nil && path == b.path(rev):
			revisions = append(revisions, rev)
		}
		return nil
	})
	if err != nil || len(revisions) == 0 {
		return err
	}
	rows, err := db.QueryContext(ctx, `SELECT r FROM unnest($1::bigint[]) r
 WHERE NOT EXISTS(SELECT FROM arclet_game_cloud.cd_objects WHERE revision=r)`, pq.Array(revisions))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var rev int64
		if err = rows.Scan(&rev); err != nil {
			return err
		}
		if err = os.Rename(b.path(rev), b.trash(rev)); err != nil {
			return err
		}
		if err = os.Chtimes(b.trash(rev), now, now); err != nil {
			return err
		}
	}
	return rows.Err()
}
