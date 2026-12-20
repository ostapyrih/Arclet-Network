-- Development Database only. Never grants Testers, Store, Files or project management.
CREATE TABLE developer_database_players (
  project text NOT NULL REFERENCES developer_projects(game) ON DELETE CASCADE,
  account_id bigint NOT NULL REFERENCES accounts ON DELETE CASCADE,
  granted_by bigint NOT NULL REFERENCES accounts ON DELETE CASCADE,
  PRIMARY KEY (project, account_id),
  CHECK (account_id <> granted_by)
);
