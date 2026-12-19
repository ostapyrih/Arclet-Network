-- Queue identity derives only from immutable, verified service builds.
-- Never import historical version-only tickets, assignments, or statistics.
CREATE TABLE service_queues(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 game text NOT NULL, environment text NOT NULL, version int NOT NULL,
 build_sha512 text NOT NULL, enabled boolean NOT NULL,
 analytics_since timestamptz NOT NULL DEFAULT statement_timestamp(),
 matched_count bigint NOT NULL DEFAULT 0, matched_players bigint NOT NULL DEFAULT 0,
 total_wait_ms bigint NOT NULL DEFAULT 0,
 UNIQUE(game,environment,build_sha512,version),
 FOREIGN KEY(game,environment,build_sha512,version)
 REFERENCES service_builds(game,environment,build_sha512,version) ON DELETE CASCADE
);
CREATE TABLE service_queue_tickets(
 queue_id bigint NOT NULL REFERENCES service_queues ON DELETE CASCADE,
 player bigint NOT NULL REFERENCES accounts ON DELETE CASCADE,
 ticket text NOT NULL UNIQUE, lease bytea NOT NULL CHECK(octet_length(lease)=32),
 entered_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 seen_at timestamptz NOT NULL DEFAULT statement_timestamp(), room text,
 tracked boolean NOT NULL DEFAULT true, PRIMARY KEY(queue_id,player)
);
CREATE INDEX service_queue_waiting ON service_queue_tickets(queue_id,entered_at,player) WHERE room IS NULL;
CREATE INDEX service_queue_seen ON service_queue_tickets(seen_at);
CREATE TABLE service_queue_outcomes(
 queue_id bigint NOT NULL REFERENCES service_queues ON DELETE CASCADE,
 bucket timestamptz NOT NULL CHECK(bucket = date_trunc('hour', bucket, 'UTC')), outcome text NOT NULL CHECK(outcome IN ('matched','expired','cancelled')),
 wait_ms integer NOT NULL CHECK((outcome='matched' AND wait_ms BETWEEN 0 AND 600000) OR (outcome<>'matched' AND wait_ms=-1)),
 searches bigint NOT NULL CHECK(searches>0), PRIMARY KEY(queue_id,bucket,outcome,wait_ms)
);
CREATE INDEX service_queue_outcome_retention ON service_queue_outcomes(bucket);
