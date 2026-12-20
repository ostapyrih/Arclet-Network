package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode"
)

const awardBuildContent = "application/vnd.arclet.build+achievement-declarations"
const awardDeclarationLimit = 32 << 10

var errAchievementDeclaration = errors.New("invalid or unbound achievement declaration")
var errAchievementConflict = errors.New("achievement declaration conflicts with the original build upload; rebuild and retry")

type releaseDeclaration struct {
	Schema  int                `json:"schema"`
	Game    string             `json:"game"`
	Version int                `json:"version"`
	SHA512  string             `json:"sha512"`
	Entries []draftDeclaration `json:"achievements"`
}

func readAchievementBuildHeader(r io.Reader, length int64) (sidecar []byte, remaining int64, err error) {
	var prefix [4]byte
	if _, e := io.ReadFull(r, prefix[:]); e != nil {
		return nil, 0, errAchievementDeclaration
	}
	n := int64(le.Uint32(prefix[:]))
	if n == 0 || n > awardDeclarationLimit || length >= 0 && length <= 4+n {
		return nil, 0, errAchievementDeclaration
	}
	sidecar, err = readBuild(r, n, awardDeclarationLimit)
	if length >= 0 {
		length -= 4 + n
	}
	return sidecar, length, err
}

func readAchievementBuild(r io.Reader, length int64) (sidecar, build []byte, err error) {
	sidecar, length, err = readAchievementBuildHeader(r, length)
	if err == nil {
		build, err = readBuild(r, length, githubFileLimit)
	}
	return
}

func validateReleaseDeclaration(raw []byte, game, hash string, version int) ([]byte, error) {
	var set releaseDeclaration
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&set) != nil || dec.Decode(new(any)) != io.EOF || set.Schema != 1 ||
		set.Game != game || set.Version != version || set.SHA512 != hash || set.Entries == nil || len(set.Entries) > awardDraftLimit {
		return nil, errAchievementDeclaration
	}
	last := ""
	for _, a := range set.Entries {
		if !awardCode.MatchString(a.Code) || a.Code <= last || a.Goal < 1 || strings.TrimSpace(a.Title) == "" || len(a.Title) > 48 ||
			strings.IndexFunc(a.Title, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return nil, errAchievementDeclaration
		}
		last = a.Code
	}
	return json.Marshal(set.Entries)
}

func recordDeveloperBuild(ctx context.Context, db *sql.DB, uid int64, insert []any, declarations []byte, private ...serviceBuild) error {
	return recordDeveloperBuildPayload(ctx, db, uid, insert, declarations, nil, private...)
}

func recordDeveloperBuildPayload(ctx context.Context, db *sql.DB, uid int64, insert []any, declarations []byte, save func(*sql.Tx) error, private ...serviceBuild) error {
	game, hash := insert[0], insert[1]
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Same lock as draft writes. Recheck ownership after the external object upload.
	var owned bool
	if err = tx.QueryRowContext(ctx, "SELECT true FROM developer_projects WHERE game=$1 AND owner_id=$2 FOR UPDATE", game, uid).Scan(&owned); err != nil {
		return err
	}
	inserted, err := tx.ExecContext(ctx, `INSERT INTO developer_builds
 (project,sha512,version,bytes,architectures,policy,compatibility,package_inspection,test_permit,test_signed_at,test_expires_at)
 VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8::jsonb,$9,$10,$11) ON CONFLICT DO NOTHING`, insert...)
	if err != nil {
		return err
	}
	n, err := inserted.RowsAffected()
	if err != nil {
		return err
	}
	if save != nil && n == 1 {
		if err := save(tx); err != nil {
			return err
		}
	}
	if declarations != nil {
		if n == 1 {
			_, err = tx.ExecContext(ctx, "INSERT INTO developer_build_achievement_declarations VALUES($1,$2,$3::jsonb)", game, hash, string(declarations))
			if err != nil {
				return err
			}
		} else {
			var same bool
			err = tx.QueryRowContext(ctx, "SELECT declarations=$3::jsonb FROM developer_build_achievement_declarations WHERE project=$1 AND sha512=$2", game, hash, string(declarations)).Scan(&same)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if !same {
				return errAchievementConflict
			}
		}
	}
	for _, build := range private {
		k := build.Key
		if k.Game != game || k.SHA512 != hash || k.Version != insert[2] ||
			(k.Environment != realmDevelopment && k.Environment != realmTesters) {
			return errConflict
		}
		if err := recordServiceBuild(ctx, tx, build); err != nil {
			return err
		}
	}
	return tx.Commit()
}
