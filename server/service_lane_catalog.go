package main

// Console inventory uses the same registered tuple as the game-service
// admission path. Never join these records to version-only policy. An
// upload that has not been shared/assigned in Testers doesn't appear there.
const serviceLaneReleaseRowsSQL = `SELECT coalesce(json_agg(r ORDER BY r.version DESC,r.build_sha512),'[]'::json)
FROM (
 SELECT s.version,s.build_sha512,s.environment AS stage,s.environment='production' AS published,
 s.wasm IS NOT NULL AS wasm,s.wasm IS NOT NULL AS wasm_registered,s.relay,s.player_create,s.capacity,s.rpc,
 'sessions' AS kind,true AS registered,(s.capacity>=2 AND (s.relay OR s.wasm IS NOT NULL)) AS queue_eligible
 FROM service_builds s JOIN developer_projects p ON p.game=s.game AND p.owner_id=$2
 WHERE s.game=$1 AND s.environment=$3 AND (
  ($3='production' AND EXISTS(SELECT FROM service_store_packages a
   WHERE (a.game,a.environment,a.version,a.build_sha512)=(s.game,s.environment,s.version,s.build_sha512)))
  OR ($3='development' AND EXISTS(SELECT FROM developer_builds b
   WHERE (b.project,b.version,b.release_digest)=(s.game,s.version,s.build_sha512)))
  OR ($3='testers' AND EXISTS(SELECT FROM developer_builds b
   WHERE (b.project,b.version,b.release_digest)=(s.game,s.version,s.build_sha512) AND (` + testPermitLive + `)
    AND (b.test_shared OR EXISTS(SELECT FROM commands c
     WHERE c.game=b.project AND c.build_hash=b.sha512 AND c.operation='test'
      AND c.state IN ('queued','running') AND c.expires>statement_timestamp()))))
 )
 ORDER BY s.version DESC,s.build_sha512 LIMIT 32
) r`
