ALTER TABLE lobbies ADD COLUMN match_mode text CHECK(match_mode IN ('relay','wasm'));
CREATE TABLE match_modules (
 game text NOT NULL,
 version integer NOT NULL,
 wasm bytea NOT NULL CHECK(octet_length(wasm) BETWEEN 8 AND 65536),
 installed_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(game,version)
);
