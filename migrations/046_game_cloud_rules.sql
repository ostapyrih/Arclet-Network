-- Optional Cloud Data schema: shared objects are independent of any player.
DO $rules$
BEGIN
 IF to_regnamespace('arclet_game_cloud') IS NULL THEN
  RETURN;
 END IF;
 IF current_database() <> 'arclet'
    OR to_regclass('arclet_game_cloud.cd_collections') IS NULL
    OR to_regclass('arclet_game_cloud.cd_objects') IS NULL THEN
  RAISE EXCEPTION 'expected the provisioned Arclet game Database schema';
 END IF;
 IF NOT EXISTS (SELECT 1 FROM information_schema.columns
   WHERE table_schema='arclet_game_cloud' AND table_name='cd_collections' AND column_name='access_rules') THEN
  ALTER TABLE arclet_game_cloud.cd_collections
   ADD COLUMN shared boolean NOT NULL DEFAULT false,
   ADD COLUMN access_rules jsonb,
   ADD COLUMN rules_revision bigint NOT NULL DEFAULT 0 CHECK (rules_revision >= 0),
   ADD CONSTRAINT cd_rules_shape CHECK (access_rules IS NULL OR (jsonb_typeof(access_rules)='object' AND octet_length(access_rules::text)<=8192)),
   ADD CONSTRAINT cd_shared_needs_rules CHECK (NOT shared OR access_rules IS NOT NULL);
  ALTER TABLE arclet_game_cloud.cd_objects
   DROP CONSTRAINT cd_objects_pkey,
   ALTER COLUMN owner_id DROP NOT NULL,
   ADD CONSTRAINT cd_object_scope_key UNIQUE NULLS NOT DISTINCT (environment,game,name,kind,owner_id,key);
 END IF;
END;
$rules$;
