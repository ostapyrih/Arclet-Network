package clouddata

// This constructor is intentionally not a general Production Cloud Data API.
import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
)

const ProductionCanaryGame = "cloud-db-canary"
const ProductionCanaryCollection = "diagnostics"

type ProductionCanary struct {
	store *Store
	key   Key
}

func NewProductionCanary(db *sql.DB, account, launch int64,
	resolve Resolve, checkTx func(context.Context, *sql.Tx, Scope) error) (*ProductionCanary, error) {
	if account < 1 || launch < 1 || resolve == nil || checkTx == nil {
		return nil, ErrDenied
	}
	bound := func(ctx context.Context) (Scope, error) {
		s, err := resolve(ctx)
		if err != nil || s.AccountID != account || s.Game != ProductionCanaryGame ||
			s.Environment != "production" || s.Server || !s.CanDatabase || s.CanFiles ||
			!digest.MatchString(s.BuildSHA512) {
			return Scope{}, ErrDenied
		}
		return s, nil
	}
	store, err := NewLocal(db, "production", bound, nil, nil)
	if err != nil {
		return nil, err
	}
	store.checkTx = checkTx
	return &ProductionCanary{store: store, key: Key{Kind: Database,
		Collection: ProductionCanaryCollection, Name: "native-" + strconv.FormatInt(launch, 10), Owner: account}}, nil
}

func (p *ProductionCanary) Create(ctx context.Context, doc json.RawMessage) (int64, error) {
	return p.store.Put(ctx, p.key, Condition{Schema: 1, Revision: 0}, doc)
}

func (p *ProductionCanary) Get(ctx context.Context) (Meta, json.RawMessage, error) {
	meta, doc, err := p.store.Get(ctx, p.key)
	if err == nil {
		_, err = p.store.authorize(ctx, Database)
	}
	return meta, doc, err
}
