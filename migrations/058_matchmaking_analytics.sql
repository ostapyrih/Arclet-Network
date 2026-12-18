-- Only tickets created by the new writer contribute; do not infer historical outcomes.
ALTER TABLE matchmaking_queues ADD COLUMN analytics_since timestamptz;
ALTER TABLE matchmaking_tickets ADD COLUMN analytics_tracked boolean NOT NULL DEFAULT false;

-- Anonymous hourly histograms. Keep no account, token, ticket, room or precise event timestamp.
CREATE TABLE matchmaking_outcomes (
 game text NOT NULL,
 version int NOT NULL,
 bucket timestamptz NOT NULL CHECK(bucket = date_trunc('hour', bucket, 'UTC')),
 outcome text NOT NULL CHECK(outcome IN ('matched','cancelled','expired')),
 wait_ms integer NOT NULL CHECK(
   (outcome='matched' AND wait_ms BETWEEN 0 AND 600000) OR (outcome<>'matched' AND wait_ms=-1)
 ),
 searches bigint NOT NULL CHECK(searches>0),
 PRIMARY KEY(game,version,bucket,outcome,wait_ms),
 FOREIGN KEY(game,version) REFERENCES matchmaking_queues(game,version) ON DELETE CASCADE
);

CREATE INDEX matchmaking_outcomes_retention ON matchmaking_outcomes(bucket);
