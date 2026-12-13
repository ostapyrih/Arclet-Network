-- Granted by the publisher administrator after verifying Store ownership.
CREATE TABLE game_developers (
 account_id bigint REFERENCES accounts ON DELETE CASCADE,
 game text NOT NULL CHECK(game ~ '^[a-zA-Z0-9_.-]{1,63}$'),
 PRIMARY KEY(account_id,game)
);
-- One cumulative series per game, UTC month and metering period.
CREATE TABLE service_usage (
 game text NOT NULL,
 month date NOT NULL,
 series text NOT NULL,
 player_ns bigint NOT NULL, peak integer NOT NULL,
 ingress bigint NOT NULL, egress bigint NOT NULL,
 calls bigint NOT NULL, compute_ns bigint NOT NULL,
 reads bigint NOT NULL, writes bigint NOT NULL,
 PRIMARY KEY(game,month,series)
);
