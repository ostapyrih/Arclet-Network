CREATE TABLE cloud_saves (
 owner_id bigint NOT NULL REFERENCES accounts, game text NOT NULL,
 revision bigint NOT NULL DEFAULT nextval('game_revision'),
 value bytea NOT NULL CHECK(octet_length(value)<=13027), checksum text NOT NULL,
 device text NOT NULL, updated timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(owner_id,game)
);
