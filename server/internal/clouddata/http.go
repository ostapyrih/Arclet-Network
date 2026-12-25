package clouddata

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Launch is the result of verifying a scoped lease, never client input.
type Launch struct {
	Scope
	Binding      [32]byte // fingerprint of immutable verified delegation; never serialized
	Channel      string   // "test" (Development) or "store" (Production)
	SourceSHA512 string   // exact inspected upload; never accepted from the game as authority
}

// VerifyLaunch authenticates the opaque bearer and derives a stable launch
// from authoritative records. A nil transaction requires a fresh check. When
// tx is supplied, use it for the check; on mutations lock revocable records
// until commit. Never upgrade an ordinary account/device token to a launch.
type VerifyLaunch func(ctx context.Context, tx *sql.Tx, bearer string) (Launch, error)

type localAPI struct {
	db                *sql.DB
	env               string
	gameDatabase      bool
	verify            VerifyLaunch
	inspect           Inspect
	blobs             *Blobs
	requests, uploads chan struct{}
}

// NewLocalAPI constructs an isolated player-only handler. No routes are registered.
func NewLocalAPI(db *sql.DB, env string, verify VerifyLaunch, inspect Inspect, blobs *Blobs) (http.Handler, error) {
	if db == nil || verify == nil || (env != "development" && env != "production") {
		return nil, ErrDenied
	}
	return &localAPI{db: db, env: env, verify: verify, inspect: inspect, blobs: blobs, requests: make(chan struct{}, 16), uploads: make(chan struct{}, 4)}, nil
}

// NewGameDatabaseAPI accepts only the three first-party game realms. A single
// validated lease selects one realm; a request cannot select or override it.
func NewGameDatabaseAPI(db *sql.DB, verify VerifyLaunch) (http.Handler, error) {
	return NewGameCloudAPI(db, verify, nil, nil)
}

func NewGameCloudAPI(db *sql.DB, verify VerifyLaunch, inspect Inspect, blobs *Blobs) (http.Handler, error) {
	if db == nil || verify == nil {
		return nil, ErrDenied
	}
	return &localAPI{db: db, verify: verify, gameDatabase: true, inspect: inspect, blobs: blobs, requests: make(chan struct{}, 16), uploads: make(chan struct{}, 4)}, nil
}

// Per-request binding: shared limits, but no shared mutable user identity.
func (api *localAPI) bind(ctx context.Context, token string, kind Kind) (*Store, Scope, error) {
	if kind == Files && (api.inspect == nil || api.blobs == nil) {
		return nil, Scope{}, ErrDenied
	}
	lease, err := api.verify(ctx, nil, token)
	if err != nil || lease.Server || !digest.MatchString(lease.BuildSHA512) {
		return nil, Scope{}, ErrDenied
	}
	if api.gameDatabase {
		if !(kind == Database && lease.CanDatabase || kind == Files && lease.CanFiles) ||
			!((lease.Environment == "development" && lease.Channel == "developer") || (lease.Environment == "testers" && lease.Channel == "test") || (lease.Environment == "production" && lease.Channel == "store")) {
			return nil, Scope{}, ErrDenied
		}
	} else if lease.Environment != api.env ||
		(api.env == "development" && lease.Channel != "test") || (api.env == "production" && lease.Channel != "store") {
		return nil, Scope{}, ErrDenied
	}
	s := &Store{db: api.db, env: lease.Environment, gameDatabase: api.gameDatabase, uploads: api.uploads, inspect: api.inspect, blobs: api.blobs}
	s.checkTx = func(ctx context.Context, tx *sql.Tx, expected Scope) error {
		current, err := api.verify(ctx, tx, token)
		if err != nil || current != lease || expected != lease.Scope || !lease.Expires.After(time.Now()) {
			return ErrDenied
		}
		return nil
	}
	a, err := s.validateScope(lease.Scope, kind)
	if err != nil {
		return nil, Scope{}, err
	}
	s.resolve = func(ctx context.Context) (Scope, error) { return a, s.checkTx(ctx, nil, a) }
	return s, a, nil
}

func (api *localAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	select {
	case api.requests <- struct{}{}:
		defer func() { <-api.requests }()
	default:
		problem(w, ErrQuota)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if deadline, ok := ctx.Deadline(); ok {
		controller := http.NewResponseController(w)
		_ = controller.SetReadDeadline(deadline)
		_ = controller.SetWriteDeadline(deadline)
	}
	const prefix = "/api/v1/cloud-data/"
	path, ok := strings.CutPrefix(r.URL.Path, prefix)
	if !ok || r.URL.EscapedPath() != r.URL.Path || r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, ErrInvalid)
		return
	}
	parts := strings.Split(path, "/")
	if (len(parts) != 2 && len(parts) != 3) || (parts[0] != "database" && parts[0] != "files") ||
		!label.MatchString(parts[1]) || (len(parts) == 3 && !label.MatchString(parts[2])) {
		problem(w, ErrInvalid)
		return
	}
	k := Key{Kind: Kind(parts[0]), Collection: parts[1]}
	if len(parts) == 3 {
		k.Name = parts[2]
	}
	if r.Method != "GET" && (k.Name == "" || (r.Method != "PUT" && r.Method != "DELETE")) {
		allow := "GET"
		if k.Name != "" {
			allow = "GET, PUT, DELETE"
		}
		w.Header().Set("Allow", allow)
		reply(w, 405, "method")
		return
	}
	if len(r.Header.Values("Content-Encoding")) != 0 || len(r.TransferEncoding) != 0 ||
		r.ContentLength < 0 || (r.Method != "PUT" && r.ContentLength != 0) {
		problem(w, ErrInvalid)
		return
	}
	for name, values := range r.Header {
		if !strings.HasPrefix(name, "Arclet-") {
			continue
		}
		valid := name == "Arclet-After" && k.Name == "" || (name == "Arclet-Revision" || name == "Arclet-Schema") && r.Method != "GET" ||
			name == "Arclet-Sha256" && r.Method == "PUT" && k.Kind == Files
		if !valid || len(values) != 1 || values[0] == "" {
			problem(w, ErrInvalid)
			return
		}
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(r.Header.Values("Authorization")) != 1 || len(token) < 1 || len(token) > 1024 || strings.ContainsAny(token, " \t,") {
		w.Header().Set("WWW-Authenticate", "Bearer")
		reply(w, 401, "launch_required")
		return
	}
	s, a, err := api.bind(ctx, token, k.Kind)
	if err != nil {
		problem(w, err)
		return
	}
	k.Owner = a.AccountID
	if r.Method == "GET" {
		if err := s.fetch(ctx, w, k, r.Header.Get("Arclet-After")); err != nil {
			problem(w, err)
		}
		return
	}
	schema, ok := number(r.Header.Get("Arclet-Schema"), 32)
	revision, ok2 := number(r.Header.Get("Arclet-Revision"), 64)
	if !ok || !ok2 || schema == 0 {
		problem(w, ErrInvalid)
		return
	}
	c := Condition{Schema: int(schema), Revision: revision}
	if r.Method == "DELETE" {
		if err := s.Delete(ctx, k, c); err != nil {
			problem(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	mime, limit := "application/json", int64(s.documentSizeLimit())
	if k.Kind == Files {
		mime, limit = "application/octet-stream", int64(s.fileSizeLimit())
	}
	if len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Type") != mime {
		reply(w, 415, "content_type")
		return
	}
	if r.ContentLength > limit {
		reply(w, 413, "too_large")
		return
	}
	if r.ContentLength < 1 {
		problem(w, ErrInvalid)
		return
	}
	var rev int64
	if k.Kind == Files {
		var sum [32]byte
		raw := r.Header.Get("Arclet-SHA256")
		if len(raw) != 64 || strings.ToLower(raw) != raw {
			problem(w, ErrInvalid)
			return
		}
		if _, err := hex.Decode(sum[:], []byte(raw)); err != nil {
			problem(w, ErrInvalid)
			return
		}
		rev, err = s.Upload(ctx, k, c, int(r.ContentLength), sum, r.Body)
	} else {
		doc, e := io.ReadAll(io.LimitReader(r.Body, r.ContentLength+1))
		if e != nil || int64(len(doc)) != r.ContentLength {
			problem(w, ErrInvalid)
			return
		}
		rev, err = s.Put(ctx, k, c, doc)
	}
	if err != nil {
		problem(w, err)
		return
	}
	metaHeaders(w, Meta{Schema: c.Schema, Revision: rev})
	w.WriteHeader(http.StatusNoContent)
}

func number(s string, bits int) (int64, bool) {
	n, e := strconv.ParseInt(s, 10, bits)
	return n, e == nil && n >= 0 && strconv.FormatInt(n, 10) == s
}

type item struct {
	Key      string `json:"key"`
	Schema   int    `json:"schema"`
	Revision int64  `json:"revision,string"`
	Bytes    int    `json:"bytes"`
	SHA256   string `json:"sha256,omitempty"`
}

func metaHeaders(w http.ResponseWriter, m Meta) {
	w.Header().Set("Arclet-Schema", strconv.Itoa(m.Schema))
	w.Header().Set("Arclet-Revision", strconv.FormatInt(m.Revision, 10))
	if len(m.SHA256) > 0 {
		w.Header().Set("Arclet-SHA256", hex.EncodeToString(m.SHA256))
	}
}

func (s *Store) fetch(ctx context.Context, w http.ResponseWriter, k Key, after string) error {
	if k.Name == "" {
		k.Name = after
		page, err := s.List(ctx, k)
		if err != nil {
			return err
		}
		items := make([]item, 0, len(page))
		for _, m := range page {
			items = append(items, item{m.Name, m.Schema, m.Revision, m.Bytes, hex.EncodeToString(m.SHA256)})
		}
		if _, err := s.authorize(ctx, k.Kind); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(items)
		return nil
	}
	if k.Kind == Database {
		m, b, err := s.Get(ctx, k)
		if err != nil {
			return err
		}
		if _, err := s.authorize(ctx, k.Kind); err != nil {
			return err
		}
		metaHeaders(w, m)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		_, _ = w.Write(b)
		return nil
	}
	// No unverified bytes on the wire, no database connection held by a slow client.
	tmp, err := os.CreateTemp("", "arclet-cd-out-*")
	if err != nil {
		return err
	}
	defer tmp.Close()
	if err = os.Remove(tmp.Name()); err != nil {
		return err
	}
	m, err := s.Download(ctx, k, tmp)
	if err != nil {
		return err
	}
	if _, err := s.authorize(ctx, k.Kind); err != nil {
		return err
	}
	metaHeaders(w, m)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment")
	w.Header().Set("Content-Length", strconv.Itoa(m.Bytes))
	_, _ = io.Copy(w, io.NewSectionReader(tmp, 0, int64(m.Bytes)))
	return nil
}

func reply(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}
func problem(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalid):
		reply(w, 400, "invalid")
	case errors.Is(err, ErrDenied):
		reply(w, 403, "denied")
	case errors.Is(err, ErrMissing):
		reply(w, 404, "missing")
	case errors.Is(err, ErrConflict):
		reply(w, 409, "conflict")
	case errors.Is(err, ErrQuarantine):
		reply(w, 422, "quarantined")
	case errors.Is(err, errBytes):
		reply(w, 429, "quota_bytes")
	case errors.Is(err, errItems):
		reply(w, 429, "quota_items")
	case errors.Is(err, errOwner):
		reply(w, 429, "quota_owner")
	case errors.Is(err, ErrQuota):
		w.Header().Set("Retry-After", "1")
		reply(w, 429, "busy")
	default:
		reply(w, 503, "unavailable")
	}
}
