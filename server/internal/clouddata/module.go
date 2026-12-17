package clouddata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// ModuleDatabase is transaction-bound and never exported by an HTTP client
// handler. Create it from an already verified device launch only after resolving
// the exact registered module bytes. The device never sets the Server bit.
type ModuleDatabase struct {
	store Store
	actor Scope
	tx    *sql.Tx
}

func NewModuleDatabase(tx *sql.Tx, launch Launch) (*ModuleDatabase, error) {
	if tx == nil || launch.Server || launch.Binding == ([32]byte{}) || !digest.MatchString(launch.BuildSHA512) {
		return nil, ErrDenied
	}
	s := Store{env: launch.Environment, gameDatabase: true}
	a := launch.Scope
	if _, err := s.validateScope(a, Database); err != nil {
		return nil, err
	}
	a.Server, a.Device = true, ""
	return &ModuleDatabase{store: s, actor: a, tx: tx}, nil
}

type ModuleOperation struct {
	Operation  string          `json:"operation"`
	Collection string          `json:"collection"`
	Key        string          `json:"key"`
	Schema     int             `json:"schema,omitempty"`
	Revision   int64           `json:"revision,omitempty"`
	Document   json.RawMessage `json:"document,omitempty"`
}

type ModuleResult struct {
	Revision int64           `json:"revision,omitempty"`
	Schema   int             `json:"schema,omitempty"`
	Document json.RawMessage `json:"document,omitempty"`
}

func (d *ModuleDatabase) Execute(ctx context.Context, op ModuleOperation) (out ModuleResult, err error) {
	if !label.MatchString(op.Key) || !label.MatchString(op.Collection) {
		return out, ErrInvalid
	}
	if _, err = d.store.validateScope(d.actor, Database); err != nil {
		return out, err
	}
	k := Key{Kind: Database, Collection: op.Collection, Name: op.Key, Owner: d.actor.AccountID}
	switch op.Operation {
	case "get":
		if op.Schema != 0 || op.Revision != 0 || len(op.Document) != 0 {
			return out, ErrInvalid
		}
		p, e := d.store.getPolicy(ctx, d.tx, d.actor, k, false)
		if e != nil {
			return out, e
		}
		var doc []byte
		e = d.tx.QueryRowContext(ctx, "SELECT schema_version,revision,document FROM arclet_game_cloud.cd_objects WHERE "+object, p.args(d.actor, k)...).Scan(&out.Schema, &out.Revision, &doc)
		if errors.Is(e, sql.ErrNoRows) {
			e = ErrMissing
		}
		out.Document = doc
		return out, e
	case "put", "delete":
		m := mutation{k: k, cond: Condition{Schema: op.Schema, Revision: op.Revision}}
		if op.Operation == "put" {
			if !validDocument(op.Document) || !uniqueGameDocument(op.Document) {
				return out, ErrInvalid
			}
			var canonical string
			e := d.tx.QueryRowContext(ctx, "SELECT d::text FROM (SELECT $1::jsonb AS d) v WHERE jsonb_typeof(d)='object' AND octet_length(d::text)<=$2", string(op.Document), maxDocument).Scan(&canonical)
			if e != nil {
				if errors.Is(e, sql.ErrNoRows) {
					e = ErrInvalid
				}
				return out, e
			}
			m.size, m.doc = len(canonical), canonical
		} else if len(op.Document) != 0 {
			return out, ErrInvalid
		}
		out.Revision, err = d.store.changeInTx(ctx, d.tx, d.actor, m, false)
		return out, err
	}
	return out, ErrInvalid
}
