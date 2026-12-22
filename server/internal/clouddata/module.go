package clouddata

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// ModuleData is a game's own server code acting on its Database and Files. It
// bypasses collection rules, which only guard player requests, and reaches
// every player's objects, but never leaves its game and environment. A call from
// a game acts for the verified calling player; a match or Runtime has no player.
// It is never exported by an HTTP handler. Create it only for module bytes that
// were resolved for exactly this game, environment and build.
type ModuleData struct {
	store   Store
	actor   Scope
	tx      *sql.Tx
	pending Key // of a file that arrives in parts
	parts   []byte
}

const (
	ModuleListPage = 100
	moduleReadPart = 48 << 10
)

func NewModuleData(environment, game, build string, account int64, inspect Inspect) (*ModuleData, error) {
	if environment == "" || !gameID.MatchString(game) || !digest.MatchString(build) || account < 0 {
		return nil, ErrDenied
	}
	return &ModuleData{store: Store{env: environment, gameDatabase: true, inspect: inspect},
		actor: Scope{Environment: environment, Game: game, BuildSHA512: build, AccountID: account, Server: true}}, nil
}

// Begin binds the next operations to one transaction and reads what the owner
// has enabled now. Parts of a file may span transactions.
func (d *ModuleData) Begin(ctx context.Context, tx *sql.Tx) error {
	a := &d.actor
	a.CanDatabase, a.CanFiles, d.tx = false, false, tx
	err := tx.QueryRowContext(ctx, `SELECT enabled,files_enabled FROM arclet_game_cloud.game_access
 WHERE environment=$1 AND game=$2`, a.Environment, a.Game).Scan(&a.CanDatabase, &a.CanFiles)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrDenied
	}
	a.CanFiles = a.CanFiles && d.store.inspect != nil
	return err
}

// ModuleOperation: Owner picks a player's objects in a private collection, the
// calling player by default. Without Revision a write replaces what is there;
// with 0 it only creates.
type ModuleOperation struct {
	Operation, Collection, Key string
	Kind                       Kind
	Owner                      int64
	Schema                     int
	Revision                   *int64
	Document                   json.RawMessage
	// Files travel in parts: get reads Size bytes at Offset, put with More keeps
	// Data until the last part arrives.
	Data   []byte
	More   bool
	Offset int
	// Size is also the page of a list. It starts after the key After; All lists
	// every player's objects, ordered by player, after Owner and After together.
	Size  int
	After string
	All   bool
}

type ModuleItem struct {
	Owner    int64
	Key      string
	Revision int64
	Bytes    int
}

type ModuleResult struct {
	Revision int64
	Schema   int
	Document json.RawMessage
	Bytes    int // of the whole file
	Data     []byte
	Items    []ModuleItem
	More     bool // another page follows
}

func (d *ModuleData) Execute(ctx context.Context, op ModuleOperation) (out ModuleResult, err error) {
	list, files := op.Operation == "list", op.Kind == Files
	if d.tx == nil || !label.MatchString(op.Collection) || op.Owner < 0 || (op.Kind != Database && !files) ||
		op.Schema < 0 || op.Revision != nil && *op.Revision < 0 ||
		list != (op.Key == "") || !list && !label.MatchString(op.Key) || !list && (op.After != "" || op.All) ||
		op.Operation != "put" && (len(op.Document) != 0 || len(op.Data) != 0 || op.More) ||
		!(files && op.Operation == "get") && op.Offset != 0 || !(files && op.Operation == "get" || list) && op.Size != 0 {
		return out, ErrInvalid
	}
	if files && !d.actor.CanFiles || !files && !d.actor.CanDatabase {
		return out, ErrDenied
	}
	k := Key{Kind: op.Kind, Collection: op.Collection, Name: op.Key, Owner: op.Owner}
	if k.Owner == 0 {
		k.Owner = d.actor.AccountID
	}
	if k.Owner == 0 {
		// Without a calling player only a shared collection needs no owner. Its
		// objects have none, so the placeholder never reaches a row.
		k.Owner = 1
		p, e := d.store.getPolicy(ctx, d.tx, d.actor, k, false)
		if e != nil {
			return out, e
		}
		if !p.shared && !op.All {
			return out, ErrInvalid
		}
	}
	switch op.Operation {
	case "get":
		if op.Schema != 0 || !files && op.Revision != nil {
			return out, ErrInvalid
		}
		return d.get(ctx, k, op)
	case "list":
		if op.Schema != 0 || op.Revision != nil || op.After != "" && !label.MatchString(op.After) || op.Size < 1 || op.Size > ModuleListPage {
			return out, ErrInvalid
		}
		return d.list(ctx, k, op)
	case "put", "delete":
		return d.write(ctx, k, op)
	}
	return out, ErrInvalid
}

func (d *ModuleData) get(ctx context.Context, k Key, op ModuleOperation) (out ModuleResult, err error) {
	files := k.Kind == Files
	if files && (op.Offset < 0 || op.Size < 1 || op.Size > moduleReadPart) {
		return out, ErrInvalid
	}
	p, err := d.store.getPolicy(ctx, d.tx, d.actor, k, false)
	if err != nil {
		return out, err
	}
	var doc []byte
	err = d.tx.QueryRowContext(ctx, "SELECT schema_version,revision,bytes,document FROM arclet_game_cloud.cd_objects WHERE "+object, p.args(d.actor, k)...).
		Scan(&out.Schema, &out.Revision, &out.Bytes, &doc)
	if errors.Is(err, sql.ErrNoRows) {
		return ModuleResult{}, ErrMissing
	}
	if err != nil || !files {
		out.Document, out.Bytes = doc, 0
		return out, err
	}
	// Parts of one file carry its revision, so a replaced file is never mixed.
	if op.Revision != nil && *op.Revision != out.Revision {
		return ModuleResult{}, ErrConflict
	}
	end := min(op.Offset+op.Size, out.Bytes)
	if op.Offset >= end {
		return out, nil
	}
	rows, err := d.tx.QueryContext(ctx, "SELECT payload FROM arclet_game_cloud.cd_local_blocks WHERE revision=$1 AND ordinal BETWEEN $2 AND $3 ORDER BY ordinal",
		out.Revision, op.Offset/blockSize, (end-1)/blockSize)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var data []byte
	for rows.Next() {
		var part []byte
		if err = rows.Scan(&part); err != nil {
			return out, err
		}
		data = append(data, part...)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	from := op.Offset % blockSize
	if len(data) < from+end-op.Offset {
		return out, ErrQuarantine
	}
	out.Data = data[from : from+end-op.Offset]
	return out, nil
}

func (d *ModuleData) list(ctx context.Context, k Key, op ModuleOperation) (out ModuleResult, err error) {
	p, err := d.store.getPolicy(ctx, d.tx, d.actor, k, false)
	if err != nil {
		return out, err
	}
	if op.All && p.shared {
		return out, ErrInvalid
	}
	where, args := " AND owner_id IS NOT DISTINCT FROM $5 AND key>$6", append(p.args(d.actor, k)[:5], op.After)
	if op.All {
		where, args[4] = " AND (owner_id,key)>($5,$6)", op.Owner
	}
	rows, err := d.tx.QueryContext(ctx, "SELECT coalesce(owner_id,0),key,revision,bytes FROM arclet_game_cloud.cd_objects WHERE "+collection+where+
		" ORDER BY owner_id,key LIMIT $7", append(args, op.Size+1)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var i ModuleItem
		if err = rows.Scan(&i.Owner, &i.Key, &i.Revision, &i.Bytes); err != nil {
			return out, err
		}
		if len(out.Items) == op.Size {
			out.More = true
			break
		}
		out.Items = append(out.Items, i)
	}
	return out, rows.Err()
}

func (d *ModuleData) write(ctx context.Context, k Key, op ModuleOperation) (out ModuleResult, err error) {
	m := mutation{k: k, cond: Condition{Schema: max(op.Schema, 1), Revision: anyRevision}}
	if op.Revision != nil {
		m.cond.Revision = *op.Revision
	}
	switch {
	case op.Operation == "delete":
	case k.Kind == Database:
		if len(op.Data) != 0 || op.More {
			return out, ErrInvalid
		}
		canonical, e := d.document(ctx, op.Document)
		if e != nil {
			return out, e
		}
		m.size, m.doc = len(canonical), canonical
	default:
		if len(op.Document) != 0 || len(op.Data) == 0 {
			return out, ErrInvalid
		}
		if d.pending != k {
			d.pending, d.parts = k, nil
		}
		if len(d.parts)+len(op.Data) > d.store.fileSizeLimit() {
			d.pending, d.parts = Key{}, nil
			return out, ErrInvalid
		}
		d.parts = append(d.parts, op.Data...)
		if op.More {
			out.Bytes = len(d.parts)
			return out, nil
		}
		body := d.parts
		d.pending, d.parts = Key{}, nil
		if d.store.inspect(ctx, bytes.NewReader(body)) != nil {
			return out, ErrQuarantine
		}
		sum := sha256.Sum256(body)
		m.size, m.sha = len(body), sum[:]
		m.blocks = func(tx *sql.Tx, rev int64) error {
			for i := 0; i*blockSize < len(body); i++ {
				part := body[i*blockSize : min((i+1)*blockSize, len(body))]
				if _, e := tx.ExecContext(ctx, "INSERT INTO arclet_game_cloud.cd_local_blocks(revision,ordinal,payload) VALUES($1,$2,$3)", rev, i, part); e != nil {
					return e
				}
			}
			return nil
		}
	}
	if op.Owner != 0 && op.Owner != d.actor.AccountID {
		var known bool
		if err = d.tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM public.accounts WHERE id=$1)", k.Owner).Scan(&known); err != nil {
			return out, err
		}
		if !known {
			return out, ErrMissing
		}
	}
	out.Revision, err = d.store.changeInTx(ctx, d.tx, d.actor, m, false)
	return out, err
}

// document returns the stored form. PostgreSQL refuses some valid JSON, which
// must not abort the transaction of the whole call.
func (d *ModuleData) document(ctx context.Context, doc json.RawMessage) (canonical string, err error) {
	if !validDocumentLimit(doc, d.store.documentSizeLimit()) || !uniqueGameDocument(doc) {
		return "", ErrInvalid
	}
	if _, err = d.tx.ExecContext(ctx, "SAVEPOINT module_document"); err != nil {
		return "", err
	}
	err = d.tx.QueryRowContext(ctx, "SELECT d::text FROM (SELECT $1::jsonb AS d) v WHERE octet_length(d::text)<=$2", string(doc), d.store.documentSizeLimit()).Scan(&canonical)
	var state interface{ SQLState() string }
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrInvalid
	}
	if errors.As(err, &state) && strings.HasPrefix(state.SQLState(), "22") {
		if _, err = d.tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT module_document"); err == nil {
			err = ErrInvalid
		}
	}
	return canonical, err
}
