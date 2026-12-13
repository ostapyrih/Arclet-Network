ALTER TABLE developer_builds DROP CONSTRAINT developer_builds_bytes_check;
ALTER TABLE developer_builds ADD CHECK (bytes > 0);
ALTER TABLE developer_builds ADD COLUMN original_release boolean NOT NULL DEFAULT false;
