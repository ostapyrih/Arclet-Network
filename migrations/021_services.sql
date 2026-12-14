ALTER TABLE developer_builds ADD COLUMN policy integer NOT NULL DEFAULT 0;
ALTER TABLE activity ADD COLUMN version integer;
ALTER TABLE activity ADD COLUMN seconds integer;
CREATE TABLE console_downloads (
 game text NOT NULL, version integer NOT NULL, day date NOT NULL DEFAULT (now() AT TIME ZONE 'UTC')::date,
 installs bigint NOT NULL, updates bigint NOT NULL,
 PRIMARY KEY(game,version,day)
);
