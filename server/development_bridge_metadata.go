package main

// Optional auto projection for an explicitly enabled project in the isolated
// Development database. Does NOT transfer game bytes or Production accounts,
// credentials, permissions databases, profile data, achievements or saves.
import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
)

type metadataProjection struct {
	Game          string
	Version       int
	Hash          string
	Permit        []byte
	Start, End    time.Time
	Bytes         int
	Architectures string
	Policy        uint32
}

var bridgeArchitecture = regexp.MustCompile("^[A-Za-z0-9 ,_-]{1,48}$")

func (a devBridgeAuthority) applyProjection(ctx context.Context, g devClaims, r io.Reader) (int64, error) {
	var in metadataProjection
	raw, err := io.ReadAll(io.LimitReader(r, 4097))
	if err != nil || len(raw) > 4096 {
		return 0, errDenied
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(&struct{}{}) != io.EOF || !g.devBuildScope.valid() ||
		in.Game != g.Game || in.Version != *g.Version || in.Hash != g.Hash ||
		in.Bytes < 1 || in.Bytes > testPackageBytes || len(in.Architectures) > 48 {
		return 0, errDenied
	}
	slots := int(in.Policy >> 8 & 255)
	flags := in.Policy & 0xff
	wasm := flags&4 != 0
	arch, hasWASM := strings.CutSuffix(in.Architectures, " + WASM")
	if wasm != hasWASM || !bridgeArchitecture.MatchString(arch) {
		return 0, errDenied
	}
	// Metadata may auto-register a relay build, never executable code.
	// WASM requires the operator to have registered this exact artifact in
	// Development. No other session policy bit is accepted on this bridge.
	if slots < 1 || slots > 32 || flags&^uint32(7) != 0 ||
		(!wasm && flags&2 == 0) || (wasm && !a.allowPrivateWASM) {
		return 0, errDenied
	}
	expiry, err := verifyScopedPermit(a.autoMetadata, in.Game, in.Hash, in.Permit, in.Start, in.End)
	if err != nil || time.Now().Before(in.Start) || !time.Now().Before(expiry) {
		return 0, errDenied
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var environment string
	if err = tx.QueryRowContext(ctx, "SELECT current_database()").Scan(&environment); err != nil || environment != "arclet_development" {
		return 0, errDenied
	}
	// This opt-in, per-project lock also serializes first use and removes the
	// ability to mint unbounded unrelated projects through a valid paired client.
	var enabled bool
	if err = tx.QueryRowContext(ctx, "SELECT enabled FROM development_bridge_projects WHERE game=$1 FOR UPDATE", in.Game).Scan(&enabled); err != nil || !enabled {
		return 0, errDenied
	}
	if wasm {
		// Looking up the immutable registration and built module in this
		// database prevents metadata-only, cross-version and Store fallback.
		var registered bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT FROM development_modules d
 JOIN developer_builds b ON b.project=d.game AND b.version=d.version AND b.sha512=d.sha512
 JOIN session_policy s ON s.game=d.game AND s.version=d.version
 JOIN match_modules m ON m.game=d.game AND m.version=d.version
 WHERE d.game=$1 AND d.version=$2 AND d.sha512=$3
 AND b.bytes=$4 AND b.architectures=$5 AND b.policy=$6 AND b.test_permit=$7
 AND b.test_signed_at=$8 AND b.test_expires_at=$9 AND NOT b.original_release
 AND s.capacity=$10 AND s.player_create=$11 AND s.relay=$12 AND s.wasm AND NOT s.can_save)`,
			in.Game, in.Version, in.Hash, in.Bytes, in.Architectures, in.Policy, in.Permit, in.Start, in.End,
			slots, flags&1 != 0, flags&2 != 0).Scan(&registered)
		if err != nil || !registered {
			return 0, errDenied
		}
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO developer_builds(project,version,bytes,architectures,sha512,policy,test_permit,test_signed_at,test_expires_at)
	 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(project,sha512) DO NOTHING`,
			in.Game, in.Version, in.Bytes, in.Architectures, in.Hash, in.Policy, in.Permit, in.Start, in.End)
		if err != nil {
			return 0, err
		}
		var expected bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM developer_builds WHERE project=$1 AND sha512=$2 AND version=$3
	 AND bytes=$4 AND architectures=$5 AND policy=$6 AND test_permit=$7 AND test_signed_at=$8 AND test_expires_at=$9 AND NOT original_release)`,
			in.Game, in.Hash, in.Version, in.Bytes, in.Architectures, in.Policy, in.Permit, in.Start, in.End).Scan(&expected); err != nil || !expected {
			return 0, errDenied
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO development_modules(game,version,sha512) VALUES($1,$2,$3) ON CONFLICT(game,version) DO NOTHING`, in.Game, in.Version, in.Hash)
		if err != nil {
			return 0, err
		}
		var registration string
		if err = tx.QueryRowContext(ctx, "SELECT sha512 FROM development_modules WHERE game=$1 AND version=$2", in.Game, in.Version).Scan(&registration); err != nil || registration != in.Hash {
			return 0, errDenied
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO session_policy(game,version,capacity,player_create,relay,wasm,can_save)
	 VALUES($1,$2,$3,$4,true,false,false) ON CONFLICT(game,version) DO NOTHING`, in.Game, in.Version, slots, in.Policy&1 != 0)
		if err != nil {
			return 0, err
		}
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM session_policy WHERE game=$1 AND version=$2 AND capacity=$3
	 AND player_create=$4 AND relay AND NOT wasm AND NOT can_save)`, in.Game, in.Version, slots, in.Policy&1 != 0).Scan(&expected); err != nil || !expected {
			return 0, errDenied
		}
	}

	// Existing record storage references a local account ID. On first use
	// create a distinct service actor with no replication/real nickname/email
	// or usable password/recovery preimage.
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('arclet-dev-bridge-subject:'||$1, 0))", g.Profile); err != nil {
		return 0, err
	}
	var uid int64
	err = tx.QueryRowContext(ctx, "SELECT actor_id FROM development_bridge_subjects WHERE profile_alias=$1", g.Profile).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		nick, e := devRandom()
		if e != nil {
			return 0, e
		}
		salt, e := devRandom()
		if e != nil {
			return 0, e
		}
		pwd, e := devRandom()
		if e != nil {
			return 0, e
		}
		recovery, e := devRandom()
		if e != nil {
			return 0, e
		}
		if err = tx.QueryRowContext(ctx, `INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,$2,$3,$4) RETURNING id`,
			"svc_"+nick[:16], []byte(salt), digest(pwd), digest(recovery)).Scan(&uid); err != nil {
			return 0, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO development_bridge_subjects(profile_alias,actor_id) VALUES($1,$2)", g.Profile, uid); err != nil {
			return 0, err
		}
	} else if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return uid, nil
}
