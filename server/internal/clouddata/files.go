package clouddata

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
)

// Inspect is a trusted, fail-closed scanner/content-policy callback. No default
// scanner is provided. It gets a read-only view, not a path or a write handle.
type Inspect func(context.Context, io.Reader) error

const (
	blockSize                = 16 * 1024
	maxFile                  = 1 << 20
	MaxGameFileBytes         = 8 << 20
	GameFilesCollectionBytes = 64 << 20
)

func (s *Store) fileSizeLimit() int {
	if s.gameDatabase {
		return MaxGameFileBytes
	}
	return maxFile
}

func (s *Store) Upload(ctx context.Context, k Key, c Condition, size int, sum [32]byte, src io.Reader) (int64, error) {
	if k.Kind != Files || size <= 0 || size > s.fileSizeLimit() || src == nil {
		return 0, ErrInvalid
	}
	a, err := s.authorize(ctx, Files)
	if err != nil {
		return 0, err
	}
	if s.inspect == nil {
		return 0, ErrQuarantine
	}
	select {
	case s.uploads <- struct{}{}:
		defer func() { <-s.uploads }()
	default:
		return 0, ErrQuota
	}
	u := mutation{k: k, cond: c, size: size, sha: sum[:]}
	if _, err = s.change(ctx, a, u, true); err != nil {
		return 0, err
	}
	// A private, anonymous scratch file. No owner, collection or key reaches a path.
	tmp, err := os.CreateTemp("", "arclet-cd-*")
	if err != nil {
		return 0, err
	}
	defer tmp.Close()
	if err = os.Remove(tmp.Name()); err != nil {
		return 0, err
	} // local POSIX backend
	buf := make([]byte, blockSize)
	hash := sha256.New()
	n, err := io.CopyBuffer(io.MultiWriter(tmp, hash), io.LimitReader(src, int64(size)+1), buf)
	if err != nil || n != int64(size) || !bytes.Equal(hash.Sum(nil), sum[:]) {
		return 0, ErrQuarantine
	}
	if err = s.inspect(ctx, struct{ io.Reader }{io.NewSectionReader(tmp, 0, n)}); err != nil {
		return 0, ErrQuarantine
	}
	// Derive policy metadata from the verified bytes, never wire headers.
	prefix := buf[:min(512, size)]
	if _, err = tmp.ReadAt(prefix, 0); err != nil {
		return 0, ErrQuarantine
	}
	u.contentType, _, err = mime.ParseMediaType(http.DetectContentType(prefix))
	if err != nil {
		return 0, ErrQuarantine
	}
	// Revalidate membership, permit, digest, account, deployment and capability.
	current, err := s.authorize(ctx, Files)
	if err != nil || current != a {
		return 0, ErrDenied
	}
	u.blocks = func(tx *sql.Tx, rev int64) error {
		for i, offset := 0, 0; offset < size; i, offset = i+1, offset+blockSize {
			part := buf[:min(blockSize, size-offset)]
			if _, err := tmp.ReadAt(part, int64(offset)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO "+s.relation("cd_local_blocks")+"(revision,ordinal,payload) VALUES ($1,$2,$3)", rev, i, part); err != nil {
				return err
			}
		}
		return nil
	}
	return s.change(ctx, current, u, false)
}

// Download emits a single consistent revision. A failed transfer must be
// discarded by its receiver, never treated as a successful partial object.
func (s *Store) Download(ctx context.Context, k Key, dst io.Writer) (m Meta, err error) {
	if k.Kind != Files || !label.MatchString(k.Name) || dst == nil {
		return m, ErrInvalid
	}
	m.Name = k.Name
	err = s.read(ctx, k, func(tx *sql.Tx, args []any) error {
		e := tx.QueryRowContext(ctx, "SELECT schema_version,revision,bytes,sha256 FROM "+s.relation("cd_objects")+" WHERE "+object, args...).Scan(&m.Schema, &m.Revision, &m.Bytes, &m.SHA256)
		if errors.Is(e, sql.ErrNoRows) {
			return ErrMissing
		}
		if e != nil {
			return e
		}
		rows, e := tx.QueryContext(ctx, "SELECT ordinal,payload FROM "+s.relation("cd_local_blocks")+" WHERE revision=$1 ORDER BY ordinal", m.Revision)
		if e != nil {
			return e
		}
		defer rows.Close()
		h := sha256.New()
		written := 0
		for rows.Next() {
			var i int
			var part []byte
			if e = rows.Scan(&i, &part); e != nil {
				return e
			}
			if i*blockSize != written || len(part) != min(blockSize, m.Bytes-written) {
				return ErrQuarantine
			}
			h.Write(part)
			n, e := dst.Write(part)
			if e != nil {
				return e
			}
			if n != len(part) {
				return io.ErrShortWrite
			}
			written += n
		}
		if e = rows.Err(); e != nil {
			return e
		}
		if written != m.Bytes || !bytes.Equal(h.Sum(nil), m.SHA256) {
			return ErrQuarantine
		}
		return nil
	})
	return
}
