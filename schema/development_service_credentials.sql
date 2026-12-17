-- Isolated Development database only; not an automatic production migration.
CREATE TABLE development_service_credentials (
 credential_digest bytea PRIMARY KEY CHECK (octet_length(credential_digest) = 32),
 delegation_digest bytea UNIQUE NOT NULL CHECK (octet_length(delegation_digest) = 32),
 claims jsonb NOT NULL,
 valid_until timestamptz NOT NULL,
 replay_until timestamptz NOT NULL
);
CREATE INDEX development_service_credentials_expiration ON development_service_credentials (GREATEST(valid_until, replay_until));

-- Opaque aliases tied to an existing DEVELOPMENT-only console session.
-- Keep these bindings, profiles and sessions out of Production.
CREATE TABLE development_service_bindings (
 device_alias text PRIMARY KEY CHECK (device_alias ~ '^[0-9a-f]{64}$'),
 profile_alias text NOT NULL CHECK (profile_alias ~ '^[0-9a-f]{64}$'),
 session_digest bytea NOT NULL REFERENCES sessions(digest) ON DELETE CASCADE,
 account_id bigint NOT NULL REFERENCES accounts ON DELETE CASCADE,
 game text NOT NULL,
 version int NOT NULL,
 hash text NOT NULL CHECK (hash ~ '^[0-9a-f]{128}$'),
 slot smallint NOT NULL CHECK (slot BETWEEN 0 AND 3),
 valid_until timestamptz NOT NULL
);
CREATE INDEX development_service_bindings_session ON development_service_bindings (session_digest);
CREATE INDEX development_service_bindings_expiration ON development_service_bindings (valid_until);
