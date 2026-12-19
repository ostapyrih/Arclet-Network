-- Registry of exact verified launch builds in the common Network worker.
-- Existing version-only policy, modules, rooms and telemetry have no digest
-- provenance. This migration does not copy, label, or delete those rows.
CREATE TABLE service_builds (
  game text NOT NULL,
  environment text NOT NULL CHECK(environment IN ('production','development','testers')),
  version int NOT NULL CHECK(version BETWEEN 0 AND 16777215),
  build_sha512 text NOT NULL CHECK(build_sha512 ~ '^[0-9a-f]{128}$'),
  capacity smallint NOT NULL CHECK(capacity BETWEEN 1 AND 32),
  player_create boolean NOT NULL,
  relay boolean NOT NULL,
  wasm bytea CHECK(wasm IS NULL OR octet_length(wasm) BETWEEN 8 AND 65536),
  rpc boolean NOT NULL CHECK(NOT rpc OR wasm IS NOT NULL),
  registered_at timestamptz NOT NULL DEFAULT statement_timestamp(),
  CHECK(relay OR wasm IS NOT NULL),
  PRIMARY KEY(game,environment,build_sha512),
  UNIQUE(game,environment,build_sha512,version)
);
CREATE INDEX service_builds_recent ON service_builds(game,environment,registered_at DESC);

-- The catalog may serve different physical packages from one immutable
-- publisher upload. Only digests seen in a verified signed catalog enter here.
CREATE TABLE service_store_packages (
  game text NOT NULL,
  environment text NOT NULL DEFAULT 'production' CHECK(environment='production'),
  version int NOT NULL,
  build_sha512 text NOT NULL,
  served_sha512 text NOT NULL CHECK(served_sha512 ~ '^[0-9a-f]{128}$'),
  PRIMARY KEY(game,served_sha512),
  FOREIGN KEY(game,environment,build_sha512,version)
    REFERENCES service_builds(game,environment,build_sha512,version)
);
