package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"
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

// Call only with a game from readStoreGames (verified signed index/page/detail).
// Reprove WASM from that exact served package even if a version-only legacy
// module exists. Signed hardware variants map back to the same source build.
func syncServiceStoreBuild(ctx context.Context, db *sql.DB, g catalogGame, v int, get fetchFile) error {
	if g.Sessions == nil || !g.Sessions.valid(g) || !buildHash.MatchString(g.SHA512) {
		return errConflict
	}
	digest := g.BuildHash
	if !buildHash.MatchString(digest) {
		return errConflict
	}
	k := serviceBuildKey{g.ID, realmProduction, digest, v}
	if !k.valid() {
		return errConflict
	}
	p := g.Sessions
	out := serviceBuild{Key: k, Capacity: p.Max, PlayerCreate: p.Create, Relay: p.Relay}
	if p.WASM {
		// Once the canonical served package was imported, its exact verified
		// payload is immutable; only its additional signed aliases may change.
		var old []byte
		err := db.QueryRowContext(ctx, `SELECT b.wasm FROM service_builds b JOIN service_store_packages p USING(game,environment,version,build_sha512)
 WHERE b.game=$1 AND b.build_sha512=$2 AND b.version=$3 AND p.served_sha512=$4`, k.Game, k.SHA512, k.Version, g.SHA512).Scan(&old)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			out.WASM = old
		} else {
			raw, e := get(ctx, "games/"+g.ID+"-"+g.Version+".arc", int(g.Size))
			if e != nil {
				return e
			}
			module, parsed, e := extract(g, raw)
			if e != nil || parsed != v {
				return errConflict
			}
			out.WASM = module
		}
		vm, e := newVM(out.WASM)
		if e != nil {
			return e
		}
		out.RPC = vm.hasRPC()
		vm.close()
	}
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e := recordServiceBuild(ctx, tx, out); e != nil {
		return e
	}
	aliases := []string{g.SHA512}
	for _, arch := range []string{"esp32", "esp32s3", "riscv"} {
		if a, ok := g.Downloads[arch]; ok && a.Size > 0 && a.Size <= 2<<20 && buildHash.MatchString(a.SHA512) {
			aliases = append(aliases, a.SHA512)
		}
	}
	for _, a := range aliases {
		if _, e := tx.ExecContext(ctx, `INSERT INTO service_store_packages(game,version,build_sha512,served_sha512)
 VALUES($1,$2,$3,$4) ON CONFLICT(game,served_sha512) DO NOTHING`, k.Game, k.Version, k.SHA512, a); e != nil {
			return e
		}
		var same bool
		if e := tx.QueryRowContext(ctx, `SELECT version=$2 AND build_sha512=$3 FROM service_store_packages
 WHERE game=$1 AND served_sha512=$4`, k.Game, k.Version, k.SHA512, a).Scan(&same); e != nil {
			return e
		}
		if !same {
			return errConflict
		}
	}
	return tx.Commit()
}

type serviceBuildActivation struct {
	Environment string `json:"environment"`
	Digest      string `json:"buildSHA512"`
	Version     *int   `json:"version"`
}

type serviceBuildFetcher func(context.Context, string, string) ([]byte, error)

type privateServiceBuild struct {
	rawPermit  []byte
	start, end sql.NullTime
	size       int
	policy     uint32
}

func findPrivateServiceBuild(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, k serviceBuildKey, uid int64, lock bool) (privateServiceBuild, error) {
	var out privateServiceBuild
	guard := ""
	if lock {
		guard = " FOR SHARE OF b,p"
	}
	e := q.QueryRowContext(ctx, `SELECT b.test_permit,b.test_signed_at,b.test_expires_at,b.bytes,b.policy
 FROM developer_builds b JOIN developer_projects p ON p.game=b.project
 WHERE b.project=$1 AND b.version=$2 AND b.sha512=$3 AND p.owner_id=$4 AND b.policy<>0 AND b.bytes BETWEEN 1 AND 2097152
 AND ($5='development' OR ($5='testers' AND (`+testPermitLive+`)
 AND (b.test_shared OR EXISTS(SELECT FROM commands c WHERE c.game=b.project AND c.build_hash=b.sha512 AND
 c.operation='test' AND c.state IN ('queued','running') AND c.expires>statement_timestamp()))))`+guard,
		k.Game, k.Version, k.SHA512, uid, k.Environment).Scan(&out.rawPermit, &out.start, &out.end, &out.size, &out.policy)
	return out, e
}

func (p privateServiceBuild) authorize(k serviceBuildKey, signer ed25519.PublicKey, now time.Time) error {
	if k.Environment == realmDevelopment {
		// The authenticated owner registered the exact inspected immutable
		// upload; Dev may boot locally without an AT28 Testers permit.
		return nil
	}
	if k.Environment != realmTesters || !p.start.Valid || !p.end.Valid || now.Before(p.start.Time) || !now.Before(p.end.Time) {
		return errDenied
	}
	_, e := verifyScopedPermit(signer, k.Game, k.SHA512, p.rawPermit, p.start.Time, p.end.Time)
	return e
}

// Only pass a package already inspected by inspectDeveloperPackage. In
// particular its segment lengths and declared WASM policy have been checked.
func compilePrivateServiceBuild(k serviceBuildKey, p developerPackage, blob []byte) (serviceBuild, error) {
	if !k.valid() || k.Environment == realmProduction || p.policy == 0 || p.version != k.Version {
		return serviceBuild{}, errConflict
	}
	b := serviceBuild{Key: k, Capacity: int(p.policy >> 8 & 255), PlayerCreate: p.policy&1 != 0, Relay: p.policy&2 != 0}
	if p.policy&4 != 0 {
		table, count := int(le.Uint32(blob[16:])), int(le.Uint32(blob[20:]))
		for i := 0; i < count; i++ {
			seg := blob[table+i*32:]
			if le.Uint16(seg) != 128 {
				continue
			}
			start, n := int(le.Uint32(seg[8:])), int(le.Uint32(seg[12:]))
			b.WASM = blob[start : start+n]
			break
		}
		vm, e := newVM(b.WASM)
		if e != nil {
			return serviceBuild{}, e
		}
		b.RPC = vm.hasRPC()
		vm.close()
	}
	return b, nil
}

// An immutable upload registers the policy in both private lanes. Registration
// is not authorization: live owner/build identity and a signed assigned
// Testers job are still required independently for every lease.
func compileUploadServiceBuilds(game, digest string, p developerPackage, blob []byte) ([]serviceBuild, error) {
	if p.policy == 0 {
		return nil, nil
	}
	dev, err := compilePrivateServiceBuild(serviceBuildKey{game, realmDevelopment, digest, p.version}, p, blob)
	if err != nil {
		return nil, err
	}
	test := dev
	test.Key.Environment = realmTesters
	return []serviceBuild{dev, test}, nil
}

// Recheck authorization after fetching by immutable digest, then commit a
// separate lane registration without changing the historical version-only DB.
func activatePrivateServiceBuild(ctx context.Context, db *sql.DB, uid int64, k serviceBuildKey, signer ed25519.PublicKey, fetch serviceBuildFetcher) error {
	if !k.valid() || k.Environment == realmProduction || fetch == nil {
		return errDenied
	}
	before, e := findPrivateServiceBuild(ctx, db, k, uid, false)
	if e != nil {
		return e
	}
	if e = before.authorize(k, signer, time.Now()); e != nil {
		return e
	}
	blob, e := fetch(ctx, k.Game, k.SHA512)
	if e != nil {
		return e
	}
	sum := sha512.Sum512(blob)
	if len(blob) != before.size || k.SHA512 != hex.EncodeToString(sum[:]) {
		return errConflict
	}
	p, e := inspectDeveloperPackage(k.Game, blob)
	if e != nil || p.version != k.Version || p.policy != before.policy {
		return errConflict
	}
	b, e := compilePrivateServiceBuild(k, p, blob)
	if e != nil {
		return e
	}
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	after, e := findPrivateServiceBuild(ctx, tx, k, uid, true)
	if e != nil {
		return e
	}
	if after.size != before.size || after.policy != before.policy {
		return errConflict
	}
	if e = after.authorize(k, signer, time.Now()); e != nil {
		return e
	}
	if e = recordServiceBuild(ctx, tx, b); e != nil {
		return e
	}
	return tx.Commit()
}

func serviceBuildSettings(db *sql.DB, signer ed25519.PublicKey, fetch serviceBuildFetcher) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "invalid request", 400)
			return
		}
		uid, ok := sdkAccount(w, r, db)
		if !ok {
			return
		}
		var in serviceBuildActivation
		if !devRead(w, r, &in, 1024) || in.Version == nil {
			http.Error(w, "invalid service build", 400)
			return
		}
		game := r.PathValue("game")
		k := serviceBuildKey{game, in.Environment, in.Digest, *in.Version}
		ctx, cancel := context.WithTimeout(r.Context(), 13*time.Second)
		defer cancel()
		e := activatePrivateServiceBuild(ctx, db, uid, k, signer, fetch)
		switch {
		case e == nil:
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"environment":%q,"build_sha512":%q,"version":%d,"registered":true}`, k.Environment, k.SHA512, k.Version)
		case errors.Is(e, errDenied), errors.Is(e, sql.ErrNoRows):
			http.Error(w, "build unavailable", 404)
		case errors.Is(e, errConflict), errors.Is(e, invalidModule):
			http.Error(w, "invalid service build", 409)
		default:
			http.Error(w, "service build unavailable", 503)
		}
	}
}
