-- Arclet Worlds standalone state is retired. Sessions checkpoints are separate.
DROP TABLE worlds;
DELETE FROM match_modules m
 WHERE m.capacity>0 AND NOT EXISTS (
   SELECT FROM session_policy s WHERE s.game=m.game AND s.version=m.version
 );
ALTER TABLE match_modules DROP COLUMN capacity, DROP COLUMN player_servers;

UPDATE developer_projects
SET sdk_manifest=sdk_manifest-'world', services_revision=services_revision+1
WHERE sdk_manifest ? 'world';
