-- Expand the optional game Database schema only where already provisioned.
-- The standard deploy takes a backup and runs this in its migration transaction.
DO $development$
BEGIN
 IF to_regnamespace('arclet_game_cloud') IS NULL THEN
  RETURN;
 END IF;
 IF current_database() <> 'arclet'
    OR to_regclass('arclet_game_cloud.game_access') IS NULL
    OR to_regclass('arclet_game_cloud.game_leases') IS NULL THEN
  RAISE EXCEPTION 'expected the provisioned Arclet game Database schema';
 END IF;
 ALTER TABLE arclet_game_cloud.game_access DROP CONSTRAINT game_access_environment_check,
  ADD CONSTRAINT game_access_environment_check CHECK (environment IN ('development','testers','production'));
 ALTER TABLE arclet_game_cloud.game_leases DROP CONSTRAINT game_leases_check,
  ADD CONSTRAINT game_leases_check CHECK
  ((environment='production' AND review IS NOT NULL AND job IS NULL)
  OR (environment='testers' AND review IS NULL AND job IS NOT NULL AND sha512=private_sha512)
  OR (environment='development' AND review IS NULL AND job IS NULL AND sha512=private_sha512));
END;
$development$;
