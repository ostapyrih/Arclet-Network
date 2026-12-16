-- A link survives token renewal, not detach/re-pair. Revoke all links' old
-- reporting scopes on either edge of a privacy change, even from the web.
ALTER TABLE profile_links ADD COLUMN play_scope uuid NOT NULL DEFAULT gen_random_uuid();
CREATE INDEX profile_links_account ON profile_links(account_id);
CREATE FUNCTION rotate_play_scopes() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE profile_links SET play_scope=gen_random_uuid() WHERE account_id=NEW.id;
 RETURN NEW;
END $$;
CREATE TRIGGER rotate_play_scopes AFTER UPDATE OF presence ON accounts
 FOR EACH ROW WHEN ((OLD.presence IN ('invisible','offline')) <> (NEW.presence IN ('invisible','offline')))
 EXECUTE FUNCTION rotate_play_scopes();

-- Separate from launches: an offline session can have no activity row, and
-- legacy seconds must not turn into artificial minute reports. Only retain
-- one-way identifiers for deduplication and checking the original link.
CREATE TABLE play_sessions (
 player bigint REFERENCES accounts ON DELETE CASCADE,
 session_hash bytea NOT NULL CHECK (octet_length(session_hash)=32),
 scope_hash bytea NOT NULL CHECK (octet_length(scope_hash)=32),
 game text NOT NULL CHECK (game ~ '^[a-zA-Z0-9_.-]{1,63}$'),
 version integer NOT NULL CHECK (version BETWEEN 0 AND 16777215),
 minutes integer NOT NULL CHECK (minutes BETWEEN 0 AND 65535),
 day date NOT NULL DEFAULT ((statement_timestamp() AT TIME ZONE 'UTC')::date),
 PRIMARY KEY(player,session_hash)
);
CREATE INDEX play_sessions_game_period ON play_sessions(game,day) INCLUDE(version,minutes);
