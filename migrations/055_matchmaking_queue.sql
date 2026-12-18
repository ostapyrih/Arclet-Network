-- Operational configuration per deployment, separate from immutable signed capabilities.
CREATE TABLE matchmaking_queues (
 game text NOT NULL,
 version int NOT NULL,
 transport text NOT NULL CHECK(transport IN ('relay','wasm')),
 seats smallint NOT NULL CHECK(seats BETWEEN 2 AND 32),
 enabled boolean NOT NULL,
 matched_count bigint NOT NULL DEFAULT 0,
 matched_players bigint NOT NULL DEFAULT 0,
 total_wait_ms bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(game,version),
 FOREIGN KEY(game,version) REFERENCES session_policy(game,version) ON DELETE CASCADE
);

CREATE TABLE matchmaking_tickets (
 game text NOT NULL,
 version int NOT NULL,
 player bigint NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
 ticket text NOT NULL UNIQUE,
 session_hash bytea NOT NULL,
 entered_at timestamptz NOT NULL DEFAULT now(),
 seen_at timestamptz NOT NULL DEFAULT now(),
 room text,
 PRIMARY KEY(game,version,player),
 FOREIGN KEY(game,version) REFERENCES matchmaking_queues(game,version) ON DELETE CASCADE
);
CREATE INDEX matchmaking_wait_order ON matchmaking_tickets(game,version,entered_at,player) WHERE room IS NULL;
CREATE INDEX matchmaking_last_seen ON matchmaking_tickets(seen_at);
