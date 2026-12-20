ALTER TABLE consoles ADD COLUMN placement_v1 boolean NOT NULL DEFAULT false;

ALTER TABLE commands
 ADD COLUMN storage_target text CHECK (storage_target IS NULL OR (storage_target IN ('internal','sd') AND operation IN ('import','install'))),
 ADD COLUMN package_bytes integer CHECK (package_bytes IS NULL OR (package_bytes > 0 AND operation='import'));
-- Imported packages already queued by older servers were validated on entry.
UPDATE commands SET package_bytes=octet_length(package)
WHERE operation='import' AND package IS NOT NULL AND octet_length(package)>0;
