-- The confirmed policy belongs to one device, not to the visiting player.
-- Pending revisions are never recycled, including after an ownership change.
CREATE SEQUENCE console_game_storage_revision AS bigint MAXVALUE 9007199254740991;
CREATE TABLE console_game_storage (
 device bytea PRIMARY KEY REFERENCES consoles(device) ON DELETE CASCADE,
 policy text NOT NULL CHECK (policy IN ('internal','sd','ask')),
 revision bigint NOT NULL CHECK (revision > 0),
 pending_policy text CHECK (pending_policy IN ('internal','sd','ask')),
 pending_revision bigint CHECK (pending_revision > revision),
 capable boolean NOT NULL DEFAULT true,
 conflict boolean NOT NULL DEFAULT false,
 CHECK ((pending_policy IS NULL) = (pending_revision IS NULL))
);

CREATE FUNCTION console_game_storage_owner_reset() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.owner_id IS DISTINCT FROM NEW.owner_id THEN
  DELETE FROM console_game_storage WHERE device=OLD.device;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER console_game_storage_owner_reset
 BEFORE UPDATE OF owner_id ON consoles
 FOR EACH ROW EXECUTE FUNCTION console_game_storage_owner_reset();
