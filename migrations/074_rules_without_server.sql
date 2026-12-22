-- Rules guard players only: game server code has full access to its own game,
-- so isServer is gone from the language. For a player it was always false.
DO $rules$
BEGIN
 IF to_regclass('arclet_game_cloud.cd_collections') IS NULL THEN
  RETURN;
 END IF;
 UPDATE arclet_game_cloud.cd_collections
    SET access_rules=regexp_replace(access_rules::text, '"isServer"(?!\s*:)', 'false', 'g')::jsonb,
        rules_revision=rules_revision+1
    WHERE access_rules::text ~ '"isServer"(?!\s*:)';
END;
$rules$;
