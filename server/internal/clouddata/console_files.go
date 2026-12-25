package clouddata

import (
	"context"
	"database/sql"
	"mime"
	"net/http"
	"strconv"
)

// NewConsoleData is a separate control-plane principal. It cannot issue or
// substitute for a game lease. It sees shared objects and the project owner's
// own private objects only. File validation, quota and CAS still apply.
func NewConsoleData(db *sql.DB, env string, kind Kind, scope Scope, inspect Inspect, blobs *Blobs, slots chan struct{},
	check func(context.Context, *sql.Tx, Scope) error) (*Store, error) {
	if db == nil || (kind != Files && kind != Database) || kind == Files && (inspect == nil || blobs == nil) || slots == nil || check == nil || !(env == "development" || env == "testers" || env == "production") {
		return nil, ErrDenied
	}
	s := &Store{db: db, env: env, gameDatabase: true, consoleKind: kind, inspect: inspect, blobs: blobs, uploads: slots, checkTx: check}
	if _, err := s.validateScope(scope, kind); err != nil {
		return nil, err
	}
	s.resolve = func(ctx context.Context) (Scope, error) { return scope, check(ctx, nil, scope) }
	return s, nil
}

type ConsoleFile struct {
	Key      string `json:"key"`
	Size     int    `json:"size"`
	Type     string `json:"type"`
	Schema   int    `json:"schema"`
	Revision string `json:"revision"`
}

// ConsoleListFiles returns a page of keys after k.Name.
// Use verified stored bytes, not a filename or an upload's claimed MIME type.
func (s *Store) ConsoleListFiles(ctx context.Context, k Key) (out []ConsoleFile, err error) {
	if s.consoleKind != Files || k.Kind != Files || k.Name != "" && !label.MatchString(k.Name) {
		return nil, ErrDenied
	}
	out = make([]ConsoleFile, 0)
	err = s.read(ctx, k, func(tx *sql.Tx, args []any) error {
		const namespace = "arclet_game_cloud."
		rows, e := tx.QueryContext(ctx, `SELECT o.key,o.bytes,o.schema_version,o.revision
FROM `+namespace+`cd_objects o
WHERE o.environment=$1 AND o.game=$2 AND o.name=$3 AND o.kind=$4 AND o.owner_id IS NOT DISTINCT FROM $5 AND o.key>$6 ORDER BY o.key LIMIT 64`, args...)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var row ConsoleFile
			var rev int64
			if e = rows.Scan(&row.Key, &row.Size, &row.Schema, &rev); e != nil {
				return e
			}
			row.Revision, row.Type = strconv.FormatInt(rev, 10), "application/octet-stream"
			prefix := make([]byte, 512)
			if n, e := s.blobs.readAt(rev, prefix, 0); e == nil && n > 0 {
				if kind, _, e := mime.ParseMediaType(http.DetectContentType(prefix[:n])); e == nil {
					row.Type = kind
				}
			}
			out = append(out, row)
		}
		return rows.Err()
	})
	return
}

func (s *Store) ConsoleListDocuments(ctx context.Context, k Key) ([]ConsoleFile, error) {
	if s.consoleKind != Database || k.Kind != Database {
		return nil, ErrDenied
	}
	rows, e := s.List(ctx, k)
	if e != nil {
		return nil, e
	}
	out := make([]ConsoleFile, 0, len(rows))
	for _, r := range rows {
		out = append(out, ConsoleFile{Key: r.Name, Size: r.Bytes, Type: "application/json", Schema: r.Schema, Revision: strconv.FormatInt(r.Revision, 10)})
	}
	return out, nil
}
