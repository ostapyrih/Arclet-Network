-- Storage is limited by volume per player and per game, not by counting
-- objects. Collections keep their own totals so a write need not add them up.
DO $volume$
BEGIN
 IF to_regclass('arclet_game_cloud.cd_collections') IS NULL OR EXISTS (SELECT 1 FROM pg_attribute
    WHERE attrelid=to_regclass('arclet_game_cloud.cd_collections') AND attname='used_bytes' AND NOT attisdropped) THEN
  RETURN;
 END IF;
 -- An operator raises a large game's volume here; NULL is the default.
 ALTER TABLE arclet_game_cloud.game_access
  ADD COLUMN volume bigint CHECK(volume>0), ADD COLUMN files_volume bigint CHECK(files_volume>0);
 ALTER TABLE arclet_game_cloud.cd_collections
  DROP COLUMN owner_limit, DROP COLUMN byte_limit, DROP COLUMN item_limit,
  ADD COLUMN used_bytes bigint NOT NULL DEFAULT 0 CHECK(used_bytes>=0),
  ADD COLUMN used_items bigint NOT NULL DEFAULT 0 CHECK(used_items>=0);
 UPDATE arclet_game_cloud.cd_collections c SET used_bytes=o.bytes,used_items=o.items
  FROM (SELECT environment,game,name,kind,sum(bytes) AS bytes,count(*) AS items
        FROM arclet_game_cloud.cd_objects GROUP BY environment,game,name,kind) o
  WHERE (c.environment,c.game,c.name,c.kind)=(o.environment,o.game,o.name,o.kind);
 CREATE FUNCTION arclet_game_cloud.count_objects() RETURNS trigger LANGUAGE plpgsql AS $count$
 DECLARE
  n integer := CASE WHEN TG_OP='INSERT' THEN 1 ELSE -1 END;
 BEGIN
  UPDATE arclet_game_cloud.cd_collections c SET used_bytes=used_bytes+n*o.bytes,used_items=used_items+n*o.items
   FROM (SELECT environment,game,name,kind,sum(bytes)::bigint AS bytes,count(*) AS items
         FROM changed GROUP BY environment,game,name,kind) o
   WHERE (c.environment,c.game,c.name,c.kind)=(o.environment,o.game,o.name,o.kind);
  RETURN NULL;
 END;
 $count$;
 CREATE TRIGGER count_inserted AFTER INSERT ON arclet_game_cloud.cd_objects
  REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION arclet_game_cloud.count_objects();
 CREATE TRIGGER count_deleted AFTER DELETE ON arclet_game_cloud.cd_objects
  REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION arclet_game_cloud.count_objects();
 CREATE INDEX cd_objects_player ON arclet_game_cloud.cd_objects(owner_id,environment,game,kind) INCLUDE (bytes);
 CREATE INDEX module_receipts_created ON arclet_game_cloud.module_receipts(created);
END;
$volume$;
