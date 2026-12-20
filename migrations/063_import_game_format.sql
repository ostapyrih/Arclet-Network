-- Imports queued by earlier versions were validated Java packages. Keep older
-- server writes compatible during rollout: both fields may be absent, never one.
ALTER TABLE commands
 ADD COLUMN import_format text,
 ADD COLUMN import_runtime text,
 ADD CONSTRAINT import_game_format_pair CHECK (
    (import_format IS NULL AND import_runtime IS NULL)
 OR (operation='import' AND import_format IS NOT NULL AND import_runtime IS NOT NULL
     AND import_format ~ '^[a-z0-9][a-z0-9-]{0,15}$'
     AND import_runtime ~ '^[a-z0-9][a-z0-9-]{0,31}$'));

UPDATE commands
SET import_format='j2p', import_runtime='j2me'
WHERE operation='import' AND game ~ '^java-([0-9a-f]{8}|[0-9a-f]{16})$'
 AND substring(package FROM 1 FOR 4)=decode('4a32504b','hex');
