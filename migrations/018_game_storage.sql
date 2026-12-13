CREATE SEQUENCE game_revision AS bigint;
CREATE TABLE game_records (
 game text NOT NULL, owner_id bigint NOT NULL REFERENCES accounts, collection text NOT NULL,
 key text NOT NULL, revision bigint NOT NULL DEFAULT nextval('game_revision'),
 public boolean NOT NULL, value bytea NOT NULL CHECK(octet_length(value)<=128),
 PRIMARY KEY(game,owner_id,collection,key)
);
CREATE TABLE rpc_receipts (
 game text NOT NULL, owner_id bigint NOT NULL REFERENCES accounts, nonce text NOT NULL,
 fingerprint bytea NOT NULL, response bytea NOT NULL, created timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(game,owner_id,nonce)
);
CREATE INDEX rpc_expiry ON rpc_receipts(created);
