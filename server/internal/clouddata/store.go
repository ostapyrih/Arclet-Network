// Package clouddata is an unmounted, local Cloud Data candidate.
package clouddata

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrDenied     = errors.New("cloud data: access denied")
	ErrInvalid    = errors.New("cloud data: invalid input")
	ErrMissing    = errors.New("cloud data: not found")
	ErrConflict   = errors.New("cloud data: revision or schema changed")
	ErrQuota      = errors.New("cloud data: limit reached")
	errBytes      = fmt.Errorf("%w: collection bytes", ErrQuota)
	errItems      = fmt.Errorf("%w: collection items", ErrQuota)
	errOwner      = fmt.Errorf("%w: owner", ErrQuota)
	ErrQuarantine = errors.New("cloud data: cannot promote file")
	gameID        = regexp.MustCompile("^[A-Za-z0-9_.-]{1,63}$")
	label         = regexp.MustCompile("^[A-Za-z0-9_-]{1,48}$")
	digest        = regexp.MustCompile("^[0-9a-f]{128}$")
)

type Kind string

const (
	Database    Kind = "database"
	Files       Kind = "files"
	maxDocument      = 4096
	pageSize         = 16
)

// Scope is trusted resolver OUTPUT only. Never decode from game input.
// The resolver must authenticate the device or internal server principal,
// authorize the exact game + build on this deployment, verify test permit,
// expiry and current membership, and read capabilities from trusted policy.
// Server is ONLY for a separate internal principal acting for AccountID.
type Scope struct {
	Environment, Game, BuildSHA512 string
	Version                        int
	AccountID                      int64
	Device                         string
	Server, CanDatabase, CanFiles  bool
	Expires                        time.Time
}
type Resolve func(context.Context) (Scope, error)
type Store struct {
	db           *sql.DB
	env          string
	gameDatabase bool
	consoleKind  Kind
	resolve      Resolve
	inspect      Inspect
	blobs        *Blobs
	uploads      chan struct{}
	checkTx      func(context.Context, *sql.Tx, Scope) error
}

func NewLocal(db *sql.DB, environment string, resolve Resolve, inspect Inspect, blobs *Blobs) (*Store, error) {
	if db == nil || (environment != "development" && environment != "production") || resolve == nil {
		return nil, ErrDenied
	}
	return &Store{db: db, env: environment, resolve: resolve, inspect: inspect, blobs: blobs, uploads: make(chan struct{}, 4)}, nil
}

func (s *Store) authorize(ctx context.Context, k Kind) (Scope, error) {
	if err := ctx.Err(); err != nil {
		return Scope{}, err
	}
	a, err := s.resolve(ctx)
	if err != nil {
		return Scope{}, ErrDenied
	}
	return s.validateScope(a, k)
}

func (s *Store) validateScope(a Scope, k Kind) (Scope, error) {
	if s.consoleKind != "" {
		if k != s.consoleKind || a.Environment != s.env || !gameID.MatchString(a.Game) || a.AccountID < 1 || !a.Expires.After(time.Now()) {
			return Scope{}, ErrDenied
		}
		return a, nil
	}
	if a.Environment != s.env || !gameID.MatchString(a.Game) || a.AccountID <= 0 ||
		a.Version < 0 || !a.Expires.After(time.Now()) ||
		(!a.Server && a.Device == "") || (a.Server && a.Device != "") ||
		((a.Environment == "development" || a.BuildSHA512 != "") && !digest.MatchString(a.BuildSHA512)) ||
		!(k == Database && a.CanDatabase || k == Files && a.CanFiles) {
		return Scope{}, ErrDenied
	}
	return a, nil
}

// Owner may select a public read. Writes always require the resolved account.
type Key struct {
	Kind             Kind
	Collection, Name string
	Owner            int64
}
type Meta struct {
	Name     string
	Schema   int
	Revision int64
	Bytes    int
	SHA256   []byte
}
type policy struct {
	schema, perOwner, bytes, items int
	read, write                    string
	shared                         bool
	rules                          *Rules
}

func (k Key) args(a Scope) []any {
	return []any{a.Environment, a.Game, k.Collection, k.Kind, k.Owner, k.Name}
}

const collection = "environment=$1 AND game=$2 AND name=$3 AND kind=$4"
const object = collection + " AND owner_id IS NOT DISTINCT FROM $5 AND key=$6"

// Take the same collection lock for all mutations to serialize quota and CAS.
// Database namespace is a construction-time property, not request input.
func (s *Store) relation(name string) string {
	if s.gameDatabase {
		return "arclet_game_cloud." + name
	}
	return "arclet_cloud_data." + name
}

func (s *Store) getPolicy(ctx context.Context, tx *sql.Tx, a Scope, k Key, write bool) (policy, error) {
	var p policy
	if k.Owner < 1 || !label.MatchString(k.Collection) || s.consoleKind != "" && (k.Owner != a.AccountID || k.Kind != s.consoleKind) {
		return p, ErrInvalid
	}
	cols := "schema_version,read_acl,write_acl"
	dest := []any{&p.schema, &p.read, &p.write}
	var rawRules []byte
	if s.gameDatabase {
		cols += ",shared,access_rules"
		dest = append(dest, &p.shared, &rawRules)
	} else {
		cols += ",owner_limit,byte_limit,item_limit"
		dest = append(dest, &p.perOwner, &p.bytes, &p.items)
	}
	q := "SELECT " + cols + " FROM " + s.relation("cd_collections") + " WHERE " + collection
	if write {
		q += " FOR UPDATE"
	}
	full := a.Server && s.gameDatabase // the game's own server code
	err := tx.QueryRowContext(ctx, q, k.args(a)[:4]...).Scan(dest...)
	if full && errors.Is(err, sql.ErrNoRows) {
		return p, ErrMissing
	}
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrDenied
	}
	if err != nil {
		return p, err
	}
	if full {
		return p, nil // rules guard players only
	}
	if len(rawRules) > 0 {
		p.rules, err = CompileRules(rawRules)
		if err != nil || !p.rules.Supports(k.Kind) {
			return p, ErrDenied
		}
	} else if p.shared || s.consoleKind == Files {
		return p, ErrDenied
	}
	if p.rules != nil {
		if s.consoleKind == "" && !write && !p.allows(RuleRead, a, k) {
			return p, ErrDenied
		}
		return p, nil
	}
	if write && (k.Owner != a.AccountID || (!a.Server && p.write != "owner")) {
		return p, ErrDenied
	}
	if !a.Server && (p.read == "server" || p.read == "owner" && k.Owner != a.AccountID) {
		return p, ErrDenied
	}
	return p, nil
}

func (p policy) args(a Scope, k Key) []any {
	args := k.args(a)
	if p.shared {
		args[4] = nil
	}
	return args
}
func (p policy) allows(action RuleAction, a Scope, k Key) bool {
	return p.rules.Allows(action, RuleFacts{SignedIn: !a.Server, IsOwner: !p.shared && a.AccountID == k.Owner})
}

func (s *Store) read(ctx context.Context, k Key, fn func(*sql.Tx, []any) error) error {
	a, err := s.authorize(ctx, k.Kind)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if s.checkTx != nil && s.checkTx(ctx, tx, a) != nil {
		return ErrDenied
	}
	p, err := s.getPolicy(ctx, tx, a, k, false)
	if err != nil {
		return err
	}
	return fn(tx, p.args(a, k))
}

func (s *Store) Get(ctx context.Context, k Key) (m Meta, b json.RawMessage, err error) {
	if k.Kind != Database || !label.MatchString(k.Name) {
		return m, nil, ErrInvalid
	}
	m.Name = k.Name
	err = s.read(ctx, k, func(tx *sql.Tx, args []any) error {
		var doc []byte
		e := tx.QueryRowContext(ctx, "SELECT schema_version,revision,bytes,document FROM "+s.relation("cd_objects")+" WHERE "+object, args...).Scan(&m.Schema, &m.Revision, &m.Bytes, &doc)
		if errors.Is(e, sql.ErrNoRows) {
			return ErrMissing
		}
		b = doc
		return e
	})
	return
}

// List returns metadata only, in key order. Use the last name as an exclusive cursor.
func (s *Store) List(ctx context.Context, k Key) (out []Meta, err error) {
	if k.Name != "" && !label.MatchString(k.Name) {
		return nil, ErrInvalid
	}
	err = s.read(ctx, k, func(tx *sql.Tx, args []any) error {
		rows, e := tx.QueryContext(ctx, "SELECT key,schema_version,revision,bytes,sha256 FROM "+s.relation("cd_objects")+" WHERE "+collection+" AND owner_id IS NOT DISTINCT FROM $5 AND key>$6 ORDER BY key LIMIT $7", append(args, pageSize)...)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var m Meta
			if e = rows.Scan(&m.Name, &m.Schema, &m.Revision, &m.Bytes, &m.SHA256); e != nil {
				return e
			}
			out = append(out, m)
		}
		return rows.Err()
	})
	return
}

// anyRevision lets game server code replace an object without reading it first.
const anyRevision = -1

// Schema is the expected collection schema. Revision zero means create only.
type Condition struct {
	Schema   int
	Revision int64
}
type mutation struct {
	k           Key
	cond        Condition
	size        int // 0 for delete
	contentType string
	doc         any
	sha         []byte
	body        io.Reader // contents of a file
}

// Preflight rejects uploads without holding a connection across untrusted I/O.
// Publication checks the same constraints again under the collection lock.
func (s *Store) change(ctx context.Context, a Scope, u mutation, preflight bool) (int64, error) {
	if !label.MatchString(u.k.Name) || u.cond.Revision < 0 || u.cond.Schema <= 0 {
		return 0, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rev, err := s.changeInTx(ctx, tx, a, u, preflight)
	if err != nil || preflight {
		return rev, err
	}
	return rev, tx.Commit()
}

func (s *Store) changeInTx(ctx context.Context, tx *sql.Tx, a Scope, u mutation, preflight bool) (int64, error) {
	if !label.MatchString(u.k.Name) || u.cond.Revision < 0 && !(a.Server && u.cond.Revision == anyRevision) || u.cond.Schema <= 0 {
		return 0, ErrInvalid
	}
	if s.consoleKind != "" && s.checkTx(ctx, tx, a) != nil {
		return 0, ErrDenied
	}
	p, err := s.getPolicy(ctx, tx, a, u.k, true)
	if err != nil {
		return 0, err
	}
	args := p.args(a, u.k)
	var old int64
	var size int
	err = tx.QueryRowContext(ctx, "SELECT revision,bytes FROM "+s.relation("cd_objects")+" WHERE "+object, args...).Scan(&old, &size)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if p.rules != nil {
		action := RuleUpdate
		if u.size == 0 {
			action = RuleDelete
		} else if old == 0 {
			action = RuleCreate
		}
		if s.consoleKind == "" && !p.allows(action, a, u.k) {
			return 0, ErrDenied
		}
		if u.size > 0 && u.k.Kind == Files && !preflight {
			if u.contentType == "" || p.rules.ValidateFile(u.size, u.contentType) != nil {
				return 0, ErrInvalid
			}
		}
		if u.size > 0 && u.k.Kind == Database {
			doc, ok := u.doc.(string)
			if !ok || p.rules.ValidateDocument([]byte(doc)) != nil {
				return 0, ErrInvalid
			}
		}
	}
	if u.cond.Revision == anyRevision {
		if old == 0 && u.size == 0 {
			return 0, ErrMissing
		}
		u.cond.Revision = old
	}
	if p.schema != u.cond.Schema || old != u.cond.Revision || old == 0 && u.size == 0 {
		return 0, ErrConflict
	}
	if u.size > 0 && s.gameDatabase {
		var used, own int64
		game, player := GameVolume(u.k.Kind)
		if err = tx.QueryRowContext(ctx, `SELECT (SELECT COALESCE(sum(used_bytes+used_items*$5),0)::bigint FROM arclet_game_cloud.cd_collections WHERE environment=$1 AND game=$2 AND kind=$3),
 (SELECT COALESCE(sum(bytes+$5),0)::bigint FROM arclet_game_cloud.cd_objects WHERE environment=$1 AND game=$2 AND kind=$3 AND owner_id=$4),
 COALESCE((SELECT CASE WHEN $3='files' THEN files_volume ELSE volume END FROM arclet_game_cloud.game_access WHERE environment=$1 AND game=$2),$6)`,
			a.Environment, a.Game, u.k.Kind, args[4], objectOverhead, game).Scan(&used, &own, &game); err != nil {
			return 0, err
		}
		grow := int64(u.size - size)
		if old == 0 {
			grow += objectOverhead
		}
		switch {
		case grow > 0 && used+grow > game:
			return 0, errBytes
		case grow > 0 && !p.shared && own+grow > player:
			return 0, errOwner
		}
	} else if u.size > 0 {
		var used, count, own int
		if err = tx.QueryRowContext(ctx, "SELECT COALESCE(sum(bytes),0),count(*),count(*) FILTER(WHERE owner_id=$5) FROM "+s.relation("cd_objects")+" WHERE "+collection, args[:5]...).Scan(&used, &count, &own); err != nil {
			return 0, err
		}
		switch {
		case used-size+u.size > p.bytes:
			return 0, errBytes
		case old == 0 && count >= p.items:
			return 0, errItems
		case !p.shared && old == 0 && own >= p.perOwner:
			return 0, errOwner
		}
	}
	if preflight {
		return 0, nil
	}
	if old != 0 {
		if _, err = tx.ExecContext(ctx, "DELETE FROM "+s.relation("cd_objects")+" WHERE "+object, args...); err != nil {
			return 0, err
		}
	}
	var rev int64
	if u.size > 0 {
		err = tx.QueryRowContext(ctx, `INSERT INTO `+s.relation("cd_objects")+`(environment,game,name,kind,owner_id,key,schema_version,bytes,document,sha256)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING revision`, append(args, p.schema, u.size, u.doc, u.sha)...).Scan(&rev)
		if err != nil {
			return 0, err
		}
		if u.body != nil {
			if err = s.blobs.write(rev, u.body); err != nil {
				return 0, err
			}
		}
	}
	// Revalidate the exact same launch under the mutation transaction.
	if s.checkTx != nil && s.checkTx(ctx, tx, a) != nil {
		return 0, ErrDenied
	}
	if !a.Server && !a.Expires.After(time.Now()) {
		return 0, ErrDenied
	}
	return rev, nil
}

// Limit nesting and numeric expansion before parsing into JSONB. Keep
// exact numeric strings: no round trip through a binary float.
func validDocument(doc []byte) bool { return validDocumentLimit(doc, maxDocument) }

func validDocumentLimit(doc []byte, limit int) bool {
	if len(doc) > limit || !utf8.Valid(doc) || !json.Valid(doc) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	depth := 0
	for {
		tok, e := dec.Token()
		if e == io.EOF {
			return true
		}
		if e != nil {
			return false
		}
		switch v := tok.(type) {
		case json.Delim:
			if v == '{' || v == '[' {
				depth++
				if depth > 32 || depth == 1 && v != '{' {
					return false
				}
			} else {
				depth--
			}
		case json.Number:
			if depth == 0 {
				return false
			}
			if i := strings.IndexAny(string(v), "Ee"); i >= 0 {
				exp, err := strconv.ParseInt(string(v)[i+1:], 10, 16)
				if err != nil || exp < -128 || exp > 128 {
					return false
				}
			}
		default:
			if depth == 0 {
				return false
			}
		}
	}
}

// Game Database rejects ambiguous duplicate object keys before JSONB can
// discard a value. The input is already syntax-, size- and depth-checked.
func uniqueGameDocument(b []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var walk func() bool
	walk = func() bool {
		head, e := dec.Token()
		if e != nil {
			return false
		}
		switch head {
		case json.Delim('{'):
			seen := map[string]bool{}
			for dec.More() {
				k, e := dec.Token()
				key, ok := k.(string)
				if e != nil || !ok || seen[key] || !walk() {
					return false
				}
				seen[key] = true
			}
			end, e := dec.Token()
			return e == nil && end == json.Delim('}')
		case json.Delim('['):
			for dec.More() {
				if !walk() {
					return false
				}
			}
			end, e := dec.Token()
			return e == nil && end == json.Delim(']')
		}
		return true
	}
	return walk()
}

const MaxGameDocumentBytes = 64 << 10

// objectOverhead is charged for each object's key, revision and indexes.
const objectOverhead = 256

// GameVolume is what a game may store in one environment unless its
// game_access row sets another volume, and one player in the game's private
// collections. Objects themselves are not counted.
func GameVolume(kind Kind) (game, player int64) {
	if kind == Files {
		return 2 << 30, 128 << 20
	}
	return 2 << 30, 64 << 20
}

func (s *Store) documentSizeLimit() int {
	if s.gameDatabase {
		return MaxGameDocumentBytes
	}
	return maxDocument
}

func (s *Store) Put(ctx context.Context, k Key, c Condition, doc json.RawMessage) (int64, error) {
	a, err := s.authorize(ctx, k.Kind)
	if err != nil {
		return 0, err
	}
	if k.Kind != Database || !validDocumentLimit(doc, s.documentSizeLimit()) || s.gameDatabase && !uniqueGameDocument(doc) {
		return 0, ErrInvalid
	}
	// Bound the stored representation as well (JSONB expands numeric exponents).
	var canonical string
	err = s.db.QueryRowContext(ctx, "SELECT d::text FROM (SELECT $1::jsonb AS d) v WHERE jsonb_typeof(d)='object' AND octet_length(d::text)<=$2", string(doc), s.documentSizeLimit()).Scan(&canonical)
	if err != nil {
		var dataErr interface{ SQLState() string }
		if errors.Is(err, sql.ErrNoRows) || errors.As(err, &dataErr) && strings.HasPrefix(dataErr.SQLState(), "22") {
			return 0, ErrInvalid
		}
		return 0, err
	}
	return s.change(ctx, a, mutation{k: k, cond: c, size: len(canonical), doc: canonical}, false)
}

func (s *Store) Delete(ctx context.Context, k Key, c Condition) error {
	a, err := s.authorize(ctx, k.Kind)
	if err != nil {
		return err
	}
	_, err = s.change(ctx, a, mutation{k: k, cond: c}, false)
	return err
}
