-- Expand existing Files only; Database and installed firmware remain unchanged.
DO $capacity$
BEGIN
 IF to_regnamespace('arclet_game_cloud') IS NULL THEN
  RETURN;
 END IF;
 IF current_database() <> 'arclet'
    OR to_regclass('arclet_game_cloud.cd_local_blocks') IS NULL THEN
  RAISE EXCEPTION 'expected the provisioned Arclet Cloud Files schema';
 END IF;
 ALTER TABLE arclet_game_cloud.cd_collections
  DROP CONSTRAINT cd_collections_byte_limit_check,
  ADD CONSTRAINT cd_collections_byte_limit_check CHECK
     ((kind='database' AND byte_limit=65536) OR (kind='files' AND byte_limit IN (4194304,67108864)));
 ALTER TABLE arclet_game_cloud.cd_objects
  DROP CONSTRAINT cd_objects_kind_payload,
  ADD CONSTRAINT cd_objects_kind_payload CHECK
    ((kind='database' AND bytes BETWEEN 1 AND 4096 AND document IS NOT NULL
      AND jsonb_typeof(document)='object' AND sha256 IS NULL)
    OR (kind='files' AND bytes BETWEEN 1 AND 8388608 AND document IS NULL
      AND sha256 IS NOT NULL AND octet_length(sha256)=32));
 ALTER TABLE arclet_game_cloud.cd_local_blocks
  DROP CONSTRAINT cd_local_blocks_ordinal_check,
  ADD CONSTRAINT cd_local_blocks_ordinal_check CHECK (ordinal BETWEEN 0 AND 511);
 UPDATE arclet_game_cloud.cd_collections SET byte_limit=67108864 WHERE kind='files' AND byte_limit=4194304;
END;
$capacity$;
