package main

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
)

type serviceBuildKey struct {
	Game, Environment, SHA512 string
	Version                   int
}

func (k serviceBuildKey) valid() bool {
	return projectID.MatchString(k.Game) && validServicesRealm(k.Environment) && buildHash.MatchString(k.SHA512) &&
		k.Version >= 0 && k.Version <= 0xffffff
}

type serviceBuild struct {
	Key                      serviceBuildKey
	Capacity                 int
	PlayerCreate, Relay, RPC bool
	WASM                     []byte
}

// The tuple is immutable. A mismatched duplicate is corruption or an
// inconsistent catalog, not a reason to run different bytes under that key.
func recordServiceBuild(ctx context.Context, tx *sql.Tx, b serviceBuild) error {
	if !b.Key.valid() || b.Capacity < 1 || b.Capacity > 32 || !b.Relay && b.WASM == nil {
		return errConflict
	}
	k := b.Key
	if _, err := tx.ExecContext(ctx, `INSERT INTO service_builds(game,environment,version,build_sha512,capacity,player_create,relay,wasm,rpc)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(game,environment,build_sha512) DO NOTHING`,
		k.Game, k.Environment, k.Version, k.SHA512, b.Capacity, b.PlayerCreate, b.Relay, b.WASM, b.RPC); err != nil {
		return err
	}
	var same bool
	err := tx.QueryRowContext(ctx, `SELECT version=$3 AND capacity=$5 AND player_create=$6 AND relay=$7
 AND wasm IS NOT DISTINCT FROM $8::bytea AND rpc=$9
 FROM service_builds WHERE game=$1 AND environment=$2 AND build_sha512=$4`,
		k.Game, k.Environment, k.Version, k.SHA512, b.Capacity, b.PlayerCreate, b.Relay, b.WASM, b.RPC).Scan(&same)
	if err == nil && !same {
		return errConflict
	}
	return err
}

func loadServiceBuild(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, k serviceBuildKey) (serviceBuild, error) {
	out := serviceBuild{Key: k}
	if !k.valid() {
		return out, errDenied
	}
	e := db.QueryRowContext(ctx, `SELECT capacity,player_create,relay,wasm,rpc FROM service_builds
 WHERE game=$1 AND environment=$2 AND version=$3 AND build_sha512=$4`,
		k.Game, k.Environment, k.Version, k.SHA512).Scan(&out.Capacity, &out.PlayerCreate, &out.Relay, &out.WASM, &out.RPC)
	return out, e
}

// storedModule returns the server module built from these exact sources.
func storedModule(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, game, source string) (code []byte, rpc bool, err error) {
	err = db.QueryRowContext(ctx, `SELECT wasm,rpc FROM service_builds
 WHERE game=$1 AND build_sha512=$2 AND wasm IS NOT NULL LIMIT 1`, game, source).Scan(&code, &rpc)
	return
}

// Call only with a game from readStoreGames (verified signed index/page/detail).
// Every signed target maps back to the same release.
func syncServiceStoreBuild(ctx context.Context, db *sql.DB, g catalogGame, v int) (serviceBuild, error) {
	k := serviceBuildKey{g.ID, realmProduction, g.SourceDigest, v}
	if g.Sessions == nil || !g.Sessions.valid(g) || !k.valid() {
		return serviceBuild{}, errConflict
	}
	p := g.Sessions
	out := serviceBuild{Key: k, Capacity: p.Max, PlayerCreate: p.Create, Relay: p.Relay}
	if p.WASM {
		var e error
		if out.WASM, out.RPC, e = storedModule(ctx, db, k.Game, k.SHA512); e != nil {
			return out, fmt.Errorf("server module: %w", e)
		}
	}
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if e := recordServiceBuild(ctx, tx, out); e != nil {
		return out, e
	}
	for _, target := range slices.Sorted(maps.Keys(g.Targets)) {
		a := g.Targets[target].SHA512
		if _, e := tx.ExecContext(ctx, `INSERT INTO service_store_packages(game,version,build_sha512,served_sha512)
 VALUES($1,$2,$3,$4) ON CONFLICT(game,served_sha512) DO NOTHING`, k.Game, k.Version, k.SHA512, a); e != nil {
			return out, e
		}
		var same bool
		if e := tx.QueryRowContext(ctx, `SELECT version=$2 AND build_sha512=$3 FROM service_store_packages
 WHERE game=$1 AND served_sha512=$4`, k.Game, k.Version, k.SHA512, a).Scan(&same); e != nil {
			return out, e
		}
		if !same {
			return out, errConflict
		}
	}
	return out, tx.Commit()
}

// An immutable upload registers its policy and server module in both private
// lanes. Registration is not authorization: live owner/build identity and a
// signed assigned Testers job are still required independently for every lease.
// Only pass a package and module already checked by inspectBuiltPackage.
func compileUploadServiceBuilds(game, digest string, p developerPackage, module []byte) ([]serviceBuild, error) {
	if p.policy == 0 {
		return nil, nil
	}
	dev := serviceBuild{Key: serviceBuildKey{game, realmDevelopment, digest, p.version},
		Capacity: int(p.policy >> 8 & 255), PlayerCreate: p.policy&1 != 0, Relay: p.policy&2 != 0}
	if !dev.Key.valid() || (p.policy&4 != 0) != (module != nil) {
		return nil, errConflict
	}
	if module != nil {
		vm, err := newVM(module)
		if err != nil {
			return nil, err
		}
		dev.WASM, dev.RPC = module, vm.hasRPC()
		vm.close()
	}
	test := dev
	test.Key.Environment = realmTesters
	return []serviceBuild{dev, test}, nil
}
