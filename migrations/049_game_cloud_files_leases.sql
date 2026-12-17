-- Files are separately opted into by the project owner in each environment.
DO $files$
BEGIN
 IF to_regnamespace('arclet_game_cloud') IS NULL THEN
  RETURN;
 END IF;
 IF current_database() <> 'arclet'
    OR to_regclass('arclet_game_cloud.game_access') IS NULL
    OR to_regclass('arclet_game_cloud.game_leases') IS NULL THEN
  RAISE EXCEPTION 'expected the provisioned Arclet game Cloud Data schema';
 END IF;
 IF EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid='arclet_game_cloud.game_leases'::regclass
            AND attname='kind' AND NOT attisdropped) THEN
  RETURN; -- new opt-in installations already have resource-scoped leases
 END IF;
 ALTER TABLE arclet_game_cloud.game_access
   ADD COLUMN files_enabled boolean NOT NULL DEFAULT false,
   ADD COLUMN files_epoch bigint NOT NULL DEFAULT 0 CHECK(files_epoch>=0);
 ALTER TABLE arclet_game_cloud.game_leases
   ADD COLUMN kind text NOT NULL DEFAULT 'database' CHECK(kind IN ('database','files')),
   DROP CONSTRAINT game_leases_pkey,
   ADD PRIMARY KEY(session,kind);
END;
$files$;
