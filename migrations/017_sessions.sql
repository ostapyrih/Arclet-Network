CREATE TABLE IF NOT EXISTS session_policy (
 game text NOT NULL, version integer NOT NULL,
 capacity integer NOT NULL CHECK(capacity BETWEEN 1 AND 32),
 player_create boolean NOT NULL, relay boolean NOT NULL, wasm boolean NOT NULL,
 can_save boolean NOT NULL, PRIMARY KEY(game,version),
 CHECK(relay OR wasm), CHECK(NOT can_save OR wasm)
);
-- Session lifetime and release version are independent of saved data.
CREATE TABLE IF NOT EXISTS session_saves (
 game text NOT NULL, owner_id bigint NOT NULL REFERENCES accounts, name text NOT NULL,
 state bytea NOT NULL CHECK(octet_length(state)=16384),
 PRIMARY KEY(game,owner_id,name)
);
