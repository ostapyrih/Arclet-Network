-- Expand the optional primary Database only; Files and legacy bridges are unchanged.
DO $capacity$
BEGIN
 IF to_regnamespace('arclet_game_cloud') IS NULL THEN
  RETURN;
 END IF;
 IF current_database() <> 'arclet'
    OR to_regclass('arclet_game_cloud.cd_objects') IS NULL THEN
  RAISE EXCEPTION 'expected the provisioned Arclet Cloud Database schema';
 END IF;
 ALTER TABLE arclet_game_cloud.cd_collections
  DROP CONSTRAINT cd_collections_byte_limit_check,
  DROP CONSTRAINT cd_collections_owner_limit_check,
  DROP CONSTRAINT cd_collections_item_limit_check,
  ADD CONSTRAINT cd_collections_byte_limit_check CHECK
     ((kind='database' AND byte_limit IN (65536,67108864)) OR (kind='files' AND byte_limit IN (4194304,67108864))),
  ADD CONSTRAINT cd_collections_owner_limit_check CHECK
     ((kind='database' AND owner_limit IN (8,256)) OR (kind='files' AND owner_limit=8)),
  ADD CONSTRAINT cd_collections_item_limit_check CHECK
     ((kind='database' AND item_limit IN (64,1024)) OR (kind='files' AND item_limit=64));
 ALTER TABLE arclet_game_cloud.cd_objects
  DROP CONSTRAINT cd_objects_kind_payload,
  ADD CONSTRAINT cd_objects_kind_payload CHECK
    ((kind='database' AND bytes BETWEEN 1 AND 65536 AND document IS NOT NULL
      AND jsonb_typeof(document)='object' AND sha256 IS NULL)
    OR (kind='files' AND bytes BETWEEN 1 AND 8388608 AND document IS NULL
      AND sha256 IS NOT NULL AND octet_length(sha256)=32));
 UPDATE arclet_game_cloud.cd_collections
    SET byte_limit=67108864,owner_limit=256,item_limit=1024
    WHERE kind='database' AND (byte_limit,owner_limit,item_limit)<>(67108864,256,1024);
END;
$capacity$;
