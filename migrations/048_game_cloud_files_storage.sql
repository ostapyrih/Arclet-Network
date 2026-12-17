-- Expand the optional Cloud Data schema. No routes or grants are enabled here.
DO $files$
BEGIN
 IF to_regnamespace('arclet_game_cloud') IS NULL THEN
  RETURN;
 END IF;
 IF current_database() <> 'arclet'
    OR to_regclass('arclet_game_cloud.cd_collections') IS NULL
    OR to_regclass('arclet_game_cloud.cd_objects') IS NULL THEN
  RAISE EXCEPTION 'expected the provisioned Arclet game Cloud Data schema';
 END IF;
 IF to_regclass('arclet_game_cloud.cd_local_blocks') IS NOT NULL THEN
  RETURN; -- new opt-in installations already have this storage schema
 END IF;
 ALTER TABLE arclet_game_cloud.cd_collections
  DROP CONSTRAINT cd_collections_kind_check,
  DROP CONSTRAINT cd_collections_byte_limit_check,
  ADD CONSTRAINT cd_collections_kind_check CHECK (kind IN ('database','files')),
  ADD CONSTRAINT cd_collections_byte_limit_check CHECK
     ((kind='database' AND byte_limit=65536) OR (kind='files' AND byte_limit=4194304)),
  ADD CONSTRAINT cd_files_need_rules CHECK (kind<>'files' OR access_rules IS NOT NULL);
 ALTER TABLE arclet_game_cloud.cd_objects
  DROP CONSTRAINT cd_objects_bytes_check,
  DROP CONSTRAINT cd_objects_document_check,
  DROP CONSTRAINT cd_objects_sha256_check,
  ALTER COLUMN document DROP NOT NULL,
  ADD CONSTRAINT cd_objects_kind_payload CHECK
    ((kind='database' AND bytes BETWEEN 1 AND 4096 AND document IS NOT NULL
      AND jsonb_typeof(document)='object' AND sha256 IS NULL)
    OR (kind='files' AND bytes BETWEEN 1 AND 1048576 AND document IS NULL
      AND sha256 IS NOT NULL AND octet_length(sha256)=32));
 CREATE TABLE arclet_game_cloud.cd_local_blocks (
  revision bigint NOT NULL REFERENCES arclet_game_cloud.cd_objects(revision) ON DELETE CASCADE,
  ordinal smallint NOT NULL CHECK(ordinal BETWEEN 0 AND 63),
  payload bytea NOT NULL CHECK(octet_length(payload) BETWEEN 1 AND 16384),
  PRIMARY KEY(revision,ordinal)
 );
END;
$files$;
