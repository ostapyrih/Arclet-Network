CREATE TABLE lobbies (
 code text PRIMARY KEY,
 host bigint NOT NULL REFERENCES accounts,
 game text NOT NULL,
 version integer NOT NULL CHECK(version BETWEEN 0 AND 16777215),
 public_room boolean NOT NULL,
 created timestamptz NOT NULL DEFAULT now(),
 started timestamptz
);
CREATE INDEX lobby_queue ON lobbies(game,version,created) WHERE public_room AND started IS NULL;
CREATE TABLE lobby_members (
 player bigint PRIMARY KEY REFERENCES accounts,
 room text NOT NULL REFERENCES lobbies ON DELETE CASCADE,
 seat smallint NOT NULL CHECK(seat BETWEEN 0 AND 3),
 ready boolean NOT NULL DEFAULT false,
 expires timestamptz NOT NULL DEFAULT now()+interval '90 seconds',
 ticket_digest bytea UNIQUE,
 ticket_until timestamptz,
 session_digest bytea REFERENCES sessions(digest) ON UPDATE CASCADE ON DELETE SET NULL,
 UNIQUE(room,seat)
);
CREATE INDEX lobby_expiry ON lobby_members(expires);
