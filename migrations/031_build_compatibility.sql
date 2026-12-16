-- Immutable package metadata is attached to the original build digest. NULL
-- identifies a package accepted before the compatibility record was required.
ALTER TABLE developer_builds
 ADD COLUMN compatibility jsonb CHECK (jsonb_typeof(compatibility) = 'object');
