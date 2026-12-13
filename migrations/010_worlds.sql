ALTER TABLE match_modules
 ADD COLUMN capacity smallint NOT NULL DEFAULT 0 CHECK(capacity BETWEEN 0 AND 32),
 ADD COLUMN player_servers boolean NOT NULL DEFAULT false;
CREATE TABLE worlds (
 id bigserial PRIMARY KEY,
 game text NOT NULL,
 version int NOT NULL,
 creator bigint REFERENCES accounts,
 title text NOT NULL,
 state bytea CHECK(octet_length(state)=16384),
 FOREIGN KEY(game,version) REFERENCES match_modules(game,version),
 UNIQUE(game,version,creator)
);
CREATE UNIQUE INDEX official_world ON worlds(game,version) WHERE creator IS NULL;
CREATE INDEX world_list ON worlds(game,version,id);
