ALTER TABLE consoles ADD COLUMN number bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
 ADD COLUMN seen timestamptz, ADD COLUMN firmware text NOT NULL DEFAULT '',
 ADD COLUMN available bigint NOT NULL DEFAULT 0, ADD COLUMN games jsonb NOT NULL DEFAULT '{}';
CREATE TABLE commands (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 device bytea NOT NULL REFERENCES consoles,
 requester bigint NOT NULL REFERENCES accounts,
 game text NOT NULL, operation text NOT NULL CHECK(operation IN ('install','update','remove')),
 state text NOT NULL CHECK(state IN ('pending','queued','running','done','failed','rejected','cancelled')),
 detail text NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX one_active_game ON commands(device,game) WHERE state IN ('pending','queued','running');
CREATE INDEX command_queue ON commands(device,id);
