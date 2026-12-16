-- Optional for older uploads. The inspection is derived on the server and
-- kept apart from the compatibility contract already consumed by Store.
ALTER TABLE developer_builds ADD COLUMN IF NOT EXISTS package_inspection jsonb;
