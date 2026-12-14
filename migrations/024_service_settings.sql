ALTER TABLE developer_projects
 ADD COLUMN IF NOT EXISTS services jsonb NOT NULL DEFAULT '{}',
 ADD COLUMN IF NOT EXISTS services_revision bigint NOT NULL DEFAULT 0;
