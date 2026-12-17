package main

import (
	"context"
	"database/sql"
	"time"
)

// Runs against only the isolated Development database. The usual Development
// web/console pairing flow already owns account creation, link and logout.
type devSQLAuthority struct{ DB *sql.DB }

func (a devSQLAuthority) Authorize(ctx context.Context, bearer string, in devIssueRequest) (devPrincipal, error) {
	if !in.devBuildScope.valid() || !keyRE.MatchString(bearer) || !keyRE.MatchString(in.Device) {
		return devPrincipal{}, errDenied
	}
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return devPrincipal{}, err
	}
	defer tx.Rollback()
	dg, device := digest(bearer), digest(in.Device)
	var uid int64
	var sessionEnd time.Time
	err = tx.QueryRowContext(ctx, `SELECT s.account_id,s.expires
 FROM sessions s JOIN profile_links p ON p.device=s.device AND p.slot=s.slot AND p.account_id=s.account_id
 WHERE s.digest=$1 AND s.device=$2 AND s.slot=$3 AND s.expires>statement_timestamp()
 FOR KEY SHARE OF s,p`, dg, device, *in.Slot).Scan(&uid, &sessionEnd)
	if err != nil {
		return devPrincipal{}, err
	}
	scope := request{Game: in.Game, Version: in.Version, Device: in.Device, Slot: *in.Slot, ServiceBuild: in.Hash}
	at28End, err := developmentScopeExpiry(ctx, tx, uid, scope)
	if err != nil {
		return devPrincipal{}, err
	}
	expires := minTime(time.Now().Add(devDelegationTTL+devCredentialTTL), sessionEnd, at28End)
	if !time.Now().Before(expires) {
		return devPrincipal{}, errDenied
	}
	deviceAlias, err := devRandom()
	if err != nil {
		return devPrincipal{}, err
	}
	profileAlias, err := devRandom()
	if err != nil {
		return devPrincipal{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO development_service_bindings(device_alias,profile_alias,session_digest,account_id,game,version,hash,slot,valid_until)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, deviceAlias, profileAlias, dg, uid, in.Game, *in.Version, in.Hash, *in.Slot, expires)
	if err != nil {
		return devPrincipal{}, err
	}
	if err = tx.Commit(); err != nil {
		return devPrincipal{}, err
	}
	return devPrincipal{Device: deviceAlias, Profile: profileAlias}, nil
}

func (a devSQLAuthority) Current(ctx context.Context, g devClaims) (int64, error) {
	uid, _, err := devCurrentSQL(ctx, a.DB, g, false)
	return uid, err
}

type devRowReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Cloud Data writes use the same authority as exchange, but hold a shared
// lock on all revocable binding rows in the mutation transaction.
func devCurrentSQL(ctx context.Context, db devRowReader, g devClaims, lock bool) (int64, time.Time, error) {
	if !g.devBuildScope.valid() || !keyRE.MatchString(g.Device) || !keyRE.MatchString(g.Profile) {
		return 0, time.Time{}, errDenied
	}
	var uid int64
	var end time.Time
	query := `SELECT b.account_id,LEAST(b.valid_until,s.expires) FROM development_service_bindings b
 JOIN sessions s ON s.digest=b.session_digest AND s.account_id=b.account_id AND s.slot=b.slot
 JOIN profile_links p ON p.device=s.device AND p.slot=s.slot AND p.account_id=s.account_id
 WHERE b.device_alias=$1 AND b.profile_alias=$2 AND b.game=$3 AND b.version=$4 AND b.hash=$5 AND b.slot=$6
 AND b.valid_until>statement_timestamp() AND s.expires>statement_timestamp()`
	if lock {
		query += " FOR SHARE OF b,s,p"
	}
	err := db.QueryRowContext(ctx, query, g.Device, g.Profile, g.Game, *g.Version, g.Hash, *g.Slot).Scan(&uid, &end)
	return uid, end, err
}
