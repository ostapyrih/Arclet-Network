package main

import (
	"context"
	"database/sql"
	"errors"
)

const maxGameStorageRevision int64 = (1 << 53) - 1

var errGameStorageUnavailable = errors.New("waiting for compatible console settings")
var errGameStorageConflict = errors.New("storage setting changed; refresh and try again")
var errGameStorageReset = errors.New("game storage acknowledgement belongs to a reset device")

type gameStorageSync struct {
	Policy       string `json:"policy"`
	BaseRevision int64  `json:"baseRevision"`
	Dirty        bool   `json:"dirty"`
	AckRevision  *int64 `json:"ackRevision,omitempty"`
}
type gameStoragePending struct {
	Policy   string `json:"policy"`
	Revision int64  `json:"revision"`
}
type gameStorageView struct {
	Policy   string              `json:"policy"`
	Revision int64               `json:"revision"`
	Pending  *gameStoragePending `json:"pending,omitempty"`
	Conflict bool                `json:"conflict,omitempty"`
}

const nextGameStorageRevision = "nextval('console_game_storage_revision')"

func validGameStoragePolicy(policy string) bool { return policy == "ask" || validStorageTarget(policy) }

func (s *gameStorageSync) valid() bool {
	return s != nil && validGameStoragePolicy(s.Policy) && s.BaseRevision >= 0 && s.BaseRevision <= maxGameStorageRevision &&
		(s.AckRevision == nil || (!s.Dirty && *s.AckRevision > s.BaseRevision && *s.AckRevision <= maxGameStorageRevision))
}

// All callers have already serialized mutations by locking the console row.
func readGameStorage(ctx context.Context, tx *sql.Tx, device []byte) (*gameStorageView, bool, error) {
	var v gameStorageView
	var capable bool
	var p sql.NullString
	var rev sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT policy,revision,pending_policy,pending_revision,capable,conflict
 FROM console_game_storage WHERE device=$1`, device).Scan(&v.Policy, &v.Revision, &p, &rev, &capable, &v.Conflict)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if p.Valid && rev.Valid {
		v.Pending = &gameStoragePending{Policy: p.String, Revision: rev.Int64}
	}
	return &v, capable, nil
}

func stageGameStorage(ctx context.Context, tx *sql.Tx, device []byte, policy *string, base *int64) (*gameStorageView, error) {
	if policy == nil || !validGameStoragePolicy(*policy) || base == nil || *base <= 0 || *base > maxGameStorageRevision {
		return nil, errBadStorageTarget
	}
	v, capable, err := readGameStorage(ctx, tx, device)
	if err != nil {
		return nil, err
	}
	var placement bool
	if err := tx.QueryRowContext(ctx, "SELECT placement_v1 FROM consoles WHERE device=$1", device).Scan(&placement); err != nil {
		return nil, err
	}
	if !placement || !capable || v == nil {
		return nil, errGameStorageUnavailable
	}
	if v.Revision != *base || (v.Pending != nil && v.Pending.Policy != *policy) {
		return nil, errGameStorageConflict
	}
	if v.Pending != nil {
		return v, nil
	} // same pending mutation retried
	if v.Policy == *policy {
		if _, err := tx.ExecContext(ctx, "UPDATE console_game_storage SET conflict=false WHERE device=$1", device); err != nil {
			return nil, err
		}
		v.Conflict = false
		return v, nil
	}
	var revision int64
	if err := tx.QueryRowContext(ctx, `UPDATE console_game_storage SET pending_policy=$2,pending_revision=`+nextGameStorageRevision+`,conflict=false WHERE device=$1 RETURNING pending_revision`, device, *policy).Scan(&revision); err != nil {
		return nil, err
	}
	v.Pending = &gameStoragePending{Policy: *policy, Revision: revision}
	v.Conflict = false
	return v, nil
}

func syncGameStorage(ctx context.Context, tx *sql.Tx, device []byte, owner, placement, gamePrefs bool, in *gameStorageSync) (*gameStorageView, error) {
	if !owner {
		// A recently transferred console can still send one more sync with
		// its prior owner's cached policy. Drop that slice of the request
		// without invalidating the rest of the authenticated guest session.
		return nil, nil
	}
	if in != nil && (!placement || !gamePrefs || !in.valid()) {
		return nil, errBadStorageTarget
	}
	if in == nil {
		if placement && gamePrefs {
			return nil, nil // compatible owner discovery; not a downgrade
		}
		_, err := tx.ExecContext(ctx, "UPDATE console_game_storage SET capable=false WHERE device=$1 AND capable", device)
		return nil, err
	}
	v, capable, err := readGameStorage(ctx, tx, device)
	if err != nil {
		return nil, err
	}
	if v == nil {
		// A genuine clean first console sync migrates its durable Flash/SD choice.
		// Never seed from a prior owner's unacknowledged operation or a stale edit.
		if in.Dirty || in.AckRevision != nil {
			return nil, errGameStorageReset
		}
		var revision int64
		err := tx.QueryRowContext(ctx, `INSERT INTO console_game_storage(device,policy,revision)
   VALUES($1,$2,`+nextGameStorageRevision+`) RETURNING revision`, device, in.Policy).Scan(&revision)
		return &gameStorageView{Policy: in.Policy, Revision: revision}, err
	}
	if !capable {
		if _, err := tx.ExecContext(ctx, "UPDATE console_game_storage SET capable=true WHERE device=$1", device); err != nil {
			return nil, err
		}
	}
	if in.AckRevision != nil {
		if *in.AckRevision == v.Revision && in.Policy == v.Policy {
			return v, nil
		} // durable ack replay
		if in.BaseRevision != v.Revision || v.Pending == nil || *in.AckRevision != v.Pending.Revision || in.Policy != v.Pending.Policy {
			v.Conflict = true
			return v, nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE console_game_storage SET policy=pending_policy,revision=pending_revision,
   pending_policy=NULL,pending_revision=NULL,conflict=false WHERE device=$1`, device); err != nil {
			return nil, err
		}
		return &gameStorageView{Policy: v.Pending.Policy, Revision: v.Pending.Revision}, nil
	}
	if !in.Dirty {
		return v, nil
	}
	if in.BaseRevision != v.Revision {
		if in.Policy != v.Policy {
			v.Conflict = true
		}
		return v, nil
	}
	if in.Policy == v.Policy && v.Pending == nil {
		return v, nil
	}
	// Multiple offline updates with the same base cannot overwrite each other.
	// When the physical edit wins a same-base race, show that the web edit did
	// not reach the device. Its pending revision is burned, never reassigned.
	conflict := v.Pending != nil
	var revision int64
	if err := tx.QueryRowContext(ctx, `UPDATE console_game_storage SET policy=$2,revision=`+nextGameStorageRevision+`,
  pending_policy=NULL,pending_revision=NULL,conflict=$3 WHERE device=$1 RETURNING revision`, device, in.Policy, conflict).Scan(&revision); err != nil {
		return nil, err
	}
	return &gameStorageView{Policy: in.Policy, Revision: revision, Conflict: conflict}, nil
}
