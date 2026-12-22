package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode"
)

var gameID = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,63}$`)

const commandFields = `(json_build_object('id',q.id,'game',game,'title',title,'operation',operation,'state',state,'detail',detail,'nick',a.nick)::jsonb
 || CASE WHEN q.import_format IS NOT NULL AND q.import_runtime IS NOT NULL
 THEN jsonb_build_object('format',q.import_format,'runtime',q.import_runtime) ELSE '{}'::jsonb END
 || CASE WHEN q.storage_target IS NOT NULL THEN jsonb_build_object('storage_target',q.storage_target) ELSE '{}'::jsonb END
 || CASE WHEN q.package_bytes IS NOT NULL THEN jsonb_build_object('package_bytes',q.package_bytes) ELSE '{}'::jsonb END)`

// The existing firmware advertises Java using java=1. Restrict its claims to
// this pair and untyped Java records from a pre-migration writer.
const javaImportCapability = `((import_format='j2p' AND import_runtime='j2me') OR
 (import_format IS NULL AND import_runtime IS NULL AND game ~ '^java-([0-9a-f]{8}|[0-9a-f]{16})$'
  AND substring(package FROM 1 FOR 4)=decode('4a32504b','hex')))`
const consoleLabel = `coalesce(nullif(name,''),'Arclet '||number)`

func companion(ctx context.Context, tx *sql.Tx, uid int64, device []byte, op string, in request, out *result) error {
	if op == "devices" && device == nil {
		return tx.QueryRowContext(ctx, `SELECT coalesce(json_agg(json_build_object(
 'number',number,'name',`+consoleLabel+`,'owner',owner_id=$1,'online',coalesce(seen>now()-interval '45 seconds',false),
 'firmware',firmware,'free',available,'games',games,'titles',game_titles,'queue',
 (SELECT coalesce(json_agg(item),'[]') FROM (SELECT `+commandFields+` item FROM commands q JOIN accounts a ON a.id=q.requester
 WHERE q.device=c.device AND (owner_id=$1 OR requester=$1)
 ORDER BY state IN ('pending','queued','running') DESC,q.id DESC LIMIT 50) recent)
 )::jsonb || CASE WHEN c.emulator THEN '{"emulator":true}'::jsonb ELSE '{}'::jsonb END
 || CASE WHEN c.storage_snapshot IS NOT NULL THEN jsonb_build_object('storage',c.storage_snapshot,'storageSeen',c.seen) ELSE '{}'::jsonb END
 || jsonb_build_object('canPlace',c.placement_v1)
 || coalesce((SELECT jsonb_build_object('gameStorage',jsonb_build_object('policy',s.policy,'revision',s.revision)
    || CASE WHEN owner_id=$1 AND s.pending_revision IS NOT NULL THEN jsonb_build_object('pending',jsonb_build_object(
        'policy',s.pending_policy,'revision',s.pending_revision)) ELSE '{}'::jsonb END
    || CASE WHEN owner_id=$1 AND s.conflict THEN jsonb_build_object('conflict',true) ELSE '{}'::jsonb END,
    'canChangeGameStorage',c.placement_v1 AND s.capable)
    FROM console_game_storage s WHERE s.device=c.device),'{}'::jsonb)
 || CASE WHEN owner_id=$1 AND c.serial IS NOT NULL
 THEN jsonb_build_object('serial',c.serial) ELSE '{}'::jsonb END
 || CASE WHEN owner_id=$1 AND c.developer_mode
 THEN jsonb_build_object('developer',CASE WHEN c.developer_allowed THEN 'allowed' ELSE 'revoked' END) ELSE '{}'::jsonb END
 || CASE WHEN owner_id=$1 THEN jsonb_build_object('java_media',coalesce(
 (SELECT jsonb_object_agg(m.game,jsonb_strip_nulls(jsonb_build_object(
 'icon',replace(encode(m.icon,'base64'),chr(10),''),'cover',CASE WHEN m.cover IS NOT NULL THEN true END)))
 FROM java_private_media m WHERE m.device=c.device AND m.owner_id=$1 AND c.games ? m.game),'{}'))
 ELSE '{}'::jsonb END ORDER BY number),'[]') FROM consoles c JOIN profile_links USING(device) WHERE account_id=$1`, uid).Scan(&out.Devices)
	}
	// Serialize claims, acknowledgements and decisions on the same console.
	var owner int64
	var needsSerial bool
	if device == nil {
		if err := tx.QueryRowContext(ctx, `SELECT device,owner_id FROM consoles JOIN profile_links USING(device)
 WHERE number=$1 AND account_id=$2 FOR UPDATE OF consoles`, in.Console, uid).Scan(&device, &owner); err != nil {
			return err
		}
	} else {
		if op != "package" && op != "sync" && op != "pending" && op != "accept" && op != "reject" && op != "console-name" {
			return errDenied
		}
		if err := tx.QueryRowContext(ctx, "SELECT owner_id,serial IS NULL FROM consoles WHERE device=$1 FOR UPDATE", device).Scan(&owner, &needsSerial); err != nil {
			return err
		}
	}
	switch op {
	case "storage-preference":
		if in.Device != "" || in.Action != "set" || uid != owner {
			return errDenied
		}
		view, err := stageGameStorage(ctx, tx, device, in.StorageTarget, in.StorageRevision)
		out.GameStorage = view
		return err
	case "console-developer":
		// Only the console can turn its developer mode on; the site says whether
		// Development services trust it.
		if in.Device != "" || uid != owner || (in.Action != "allow" && in.Action != "revoke") {
			return errDenied
		}
		_, err := tx.ExecContext(ctx, `UPDATE consoles SET developer_allowed=$2 WHERE device=$1`, device, in.Action == "allow")
		return err
	case "console-name":
		out.Owner = uid == owner
		switch in.Action {
		case "get":
			return tx.QueryRowContext(ctx, `SELECT `+consoleLabel+` FROM consoles WHERE device=$1`, device).Scan(&out.Value)
		case "rename":
			if !out.Owner {
				return errDenied
			}
			name := strings.TrimSpace(in.Text)
			if len(name) == 0 || len(name) > 48 || strings.ContainsRune(name, '\uFFFD') ||
				strings.IndexFunc(name, func(c rune) bool { return !unicode.IsPrint(c) }) >= 0 {
				return errConflict
			}
			return tx.QueryRowContext(ctx, `UPDATE consoles SET name=$2 WHERE device=$1 RETURNING name`, device, name).Scan(&out.Value)
		default:
			return errDenied
		}
	case "package":
		if in.Operation == "test" {
			return testPackage(ctx, tx, uid, device, in, out)
		}
		if in.Device == "" {
			return errDenied
		}
		var format, runtime sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT package,import_format,import_runtime FROM commands WHERE device=$1 AND id=$2 AND state='running'
  AND operation='import' AND package IS NOT NULL AND expires>now() AND ($3 OR storage_target IS NULL) AND `+javaImportCapability, device, in.Job, in.placement).Scan(&out.payload, &format, &runtime); err != nil {
			return err
		}
		if !format.Valid && !runtime.Valid {
			// A rolling deploy may have inserted an older, untyped import.
			// Classify and validate the content before sending it.
			if entry, ok := inspectImportPackage(out.payload); !ok || entry.format != javaImportFormat || entry.runtime != javaImportRuntime {
				return errConflict
			}
		}
		return nil
	case "import":
		entry, ok := inspectImportPackage(in.payload)
		if !ok {
			return errConflict
		}
		game := entry.id
		if err := checkRemotePlacement(ctx, tx, device, in.StorageTarget, game, true, int64(len(in.payload))); err != nil {
			return err
		}
		if len(in.javaIcon) > 0 || len(in.javaCover) > 0 {
			if owner != uid {
				return errDenied
			}
			// Console row is already locked, so staging and promotion share a
			// bounded limit across existing and pending artwork.
			var count int
			if err := tx.QueryRowContext(ctx, `SELECT count(DISTINCT game) FROM (
 SELECT game FROM java_private_media WHERE device=$1 AND owner_id=$2
 UNION ALL SELECT game FROM commands WHERE device=$1 AND requester=$2 AND state IN ('queued','running')
 AND operation='import' AND (java_icon IS NOT NULL OR java_cover IS NOT NULL)
 ) all_media WHERE game<>$3`, device, uid, game).Scan(&count); err != nil {
				return err
			}
			if count >= maxJavaMediaPerConsole {
				return errJavaMediaCapacity
			}
		}
		return tx.QueryRowContext(ctx, `INSERT INTO commands(device,requester,game,operation,state,package,expires,title,java_icon,java_cover,import_format,import_runtime,storage_target,package_bytes)
 SELECT $1,$2,$3,'import',CASE WHEN $4 THEN 'queued' ELSE 'pending' END,$5,now()+interval '24 hours',$6,$7,$8,$9,$10,$11,$12
 WHERE (SELECT count(*) FROM commands WHERE device=$1 AND package IS NOT NULL)<8
 AND (SELECT count(*) FROM commands WHERE device=$1 AND state IN ('queued','running','pending'))<40 RETURNING id`,
			device, uid, game, owner == uid, in.payload, entry.title, in.javaIcon, in.javaCover, entry.format, entry.runtime, in.StorageTarget, len(in.payload)).Scan(&in.Job)
	case "enqueue":
		if !gameID.MatchString(in.Game) || (in.Operation != "install" && in.Operation != "update" && in.Operation != "remove") {
			return errDenied
		}
		if in.StorageTarget != nil && in.Operation != "install" {
			return errBadStorageTarget
		}
		if err := checkRemotePlacement(ctx, tx, device, in.StorageTarget, in.Game, false, 0); err != nil {
			return err
		}
		insertion := tx.QueryRowContext(ctx, `INSERT INTO commands(device,requester,game,operation,state,storage_target)
 SELECT $1,$2,$3,$4,CASE WHEN $5 THEN 'queued' ELSE 'pending' END,$6
 WHERE (SELECT count(*) FROM commands WHERE device=$1 AND state IN ('queued','running','pending'))<40 RETURNING id`, device, uid, in.Game, in.Operation, uid == owner, in.StorageTarget)
		return insertion.Scan(&in.Job)
	case "accept", "reject", "cancel":
		state := map[string]string{"accept": "queued", "reject": "rejected", "cancel": "cancelled"}[op]
		return tx.QueryRowContext(ctx, `UPDATE commands SET state=$3 WHERE device=$1 AND id=$2
 AND (($4 AND state='pending') OR ($3='cancelled' AND ($4 OR requester=$5) AND state IN ('pending','queued'))) RETURNING id`, device, in.Job, state, owner == uid, uid).Scan(&in.Job)
	case "pending":
		if uid != owner {
			return errDenied
		}
		return tx.QueryRowContext(ctx, `SELECT coalesce((SELECT `+commandFields+` FROM commands q JOIN accounts a ON a.id=q.requester WHERE device=$1 AND state='pending' AND ($2 OR storage_target IS NULL) ORDER BY q.id LIMIT 1),'{}')`, device, in.Device == "" || in.placement).Scan(&out.Command)
	case "sync":
		if in.Device == "" || in.Games == nil || in.Free < 0 || !in.Storage.valid() || len(in.Firmware) > 40 || len(in.Detail) > 120 {
			return errDenied
		}
		for k, v := range in.Games {
			if !gameID.MatchString(k) || v < 0 {
				return errDenied
			}
		}
		games, err := json.Marshal(in.Games)
		if err != nil {
			return err
		}
		titles := make(map[string]string, len(in.Titles))
		for id, raw := range in.Titles {
			if _, installed := in.Games[id]; installed {
				if title := companionTitle(raw); title != "" {
					titles[id] = title
				}
			}
		}
		names, err := json.Marshal(titles)
		if err != nil {
			return err
		}
		var storage interface{}
		if in.Storage != nil {
			data, err := json.Marshal(in.Storage)
			if err != nil {
				return err
			}
			storage = string(data)
		}
		if _, err = tx.ExecContext(ctx, `UPDATE consoles SET seen=now(),firmware=$2,available=$3,games=$4,
  game_titles=coalesce((SELECT jsonb_object_agg(key,value) FROM jsonb_each(game_titles) WHERE $4::jsonb ? key),'{}') || $5::jsonb,
  emulator=emulator OR $6, storage_snapshot=$7::jsonb, placement_v1=$8, target=coalesce(nullif($9,''),target),
  developer_mode=CASE WHEN $10 THEN $11 ELSE developer_mode END
  WHERE device=$1`, device, in.Firmware, in.Free, string(games), string(names), uid == owner && in.Board == "studio-s3", storage, in.placement, in.Target, uid == owner, in.DevMode); err != nil {
			return err
		}
		if in.GameStorage != nil && in.Action != "home" {
			return errBadStorageTarget
		}
		if in.Action == "home" {
			out.GameStorage, err = syncGameStorage(ctx, tx, device, uid == owner, in.placement, in.gamePrefs, in.GameStorage)
			if errors.Is(err, errGameStorageReset) {
				out.GameStorageReset = true
			} else if err != nil {
				return err
			}
		}
		if uid == owner {
			if _, err = tx.ExecContext(ctx, `DELETE FROM java_private_media WHERE device=$1 AND
 (owner_id<>$2 OR NOT ($3::jsonb ? game))`, device, owner, string(games)); err != nil {
				return err
			}
		}
		if needsSerial && uid == owner && in.Action == "home" {
			if key := serialKey(); key != nil {
				if serial := deviceSerial(key, in.FactoryMAC); serial == "" {
					out.NeedsFactorySerial = true
				} else if _, err = tx.ExecContext(ctx, `UPDATE consoles SET serial=$2
 WHERE device=$1 AND serial IS NULL`, device, serial); err != nil {
					return err
				}
			}
		}
		if uid == owner && in.Action == "home" {
			if err := mergeConsoles(ctx, tx, device, owner); err != nil {
				return err
			}
		}
		if in.Job > 0 {
			if in.Outcome != "done" && in.Outcome != "failed" && in.Outcome != "running" {
				return errDenied
			}
			if _, err = tx.ExecContext(ctx, `WITH current_job AS (
    SELECT id, detail, java_icon, java_cover, requester FROM commands
    WHERE device=$1 AND id=$2 AND state='running' AND ($8 OR storage_target IS NULL)
    AND ((java_icon IS NULL AND java_cover IS NULL) OR (requester=$6 AND $6=$7 AND expires>statement_timestamp()))
  ), updated AS (
    UPDATE commands q SET state=$3,detail=$4 FROM current_job j WHERE q.id=j.id
    RETURNING game,title,operation,state,j.detail AS prior_detail,j.java_icon,j.java_cover,j.requester
  ), media AS (
    INSERT INTO java_private_media(device,owner_id,game,icon,cover)
    SELECT $1,requester,game,java_icon,java_cover FROM updated
    WHERE state='done' AND operation='import' AND $5::jsonb ? game
    AND (java_icon IS NOT NULL OR java_cover IS NOT NULL)
    ON CONFLICT(device,game) DO UPDATE SET owner_id=excluded.owner_id,
      icon=coalesce(excluded.icon,java_private_media.icon),
      cover=coalesce(excluded.cover,java_private_media.cover)
  ), counted AS (
    INSERT INTO store_downloads_daily(game,day,installs,updates)
    SELECT game,(now() AT TIME ZONE 'UTC')::date,(operation='install')::int,(operation='update')::int
    FROM updated WHERE state='done' AND prior_detail='download' AND operation IN ('install','update') AND $5::jsonb ? game
    ON CONFLICT (game,day) DO UPDATE SET installs=store_downloads_daily.installs+excluded.installs,
     updates=store_downloads_daily.updates+excluded.updates
  ) UPDATE consoles SET game_titles=game_titles||jsonb_build_object(updated.game,updated.title) FROM updated
     WHERE device=$1 AND updated.state='done' AND operation='import' AND title<>'' AND games ? updated.game
       AND NOT game_titles ? updated.game`, device, in.Job, in.Outcome, in.Detail, string(games), uid, owner, in.placement); err != nil {
				return err
			}
		}
		return tx.QueryRowContext(ctx, `WITH picked AS (UPDATE commands SET state='running' WHERE id=(
 SELECT id FROM commands WHERE device=$1 AND ($7 OR storage_target IS NULL) AND (operation<>'import' OR ($2 AND `+javaImportCapability+`))
 AND ((java_icon IS NULL AND java_cover IS NULL) OR (requester=$4 AND $4=$5))
 AND (operation<>'test' OR ($3 AND requester=$4 AND $4=$5 AND `+firmwareTestAccess("commands.game", "$4", "commands.build_hash")+`)) AND (expires IS NULL OR expires>now()) AND state IN ('queued','running') ORDER BY (state='running') DESC,id LIMIT 1) RETURNING *)
 SELECT coalesce((SELECT `+commandFields+`::jsonb||jsonb_build_object('hash',q.build_hash)
 || CASE WHEN q.operation='test' THEN jsonb_build_object(
 'testPermit',encode((SELECT b.test_permit FROM developer_builds b WHERE b.project=q.game AND b.sha512=q.build_hash),'hex'),
 'serverTime',floor(extract(epoch FROM statement_timestamp()))::bigint) ELSE '{}'::jsonb END
 || CASE WHEN $6 AND q.operation='import' AND q.java_icon IS NOT NULL THEN
 jsonb_build_object('icon',replace(encode(q.java_icon,'base64'),chr(10),'')) ELSE '{}'::jsonb END
 FROM picked q JOIN accounts a ON a.id=q.requester),'{}'),
 `+consoleLabel+` FROM consoles WHERE device=$1`, device, in.java, in.PrivateTests && in.testLease && in.Action == "home", uid, owner, in.javaIcons, in.placement).Scan(&out.Command, &out.Value)
	}
	return errDenied
}
