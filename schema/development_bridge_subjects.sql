-- Development database only; operator authorization required for mapping a
-- pairwise pseudonym to a local service-only principal. No production IDs.
CREATE TABLE development_bridge_subjects (
 profile_alias text PRIMARY KEY CHECK (profile_alias ~ '^[0-9a-f]{64}$'),
 actor_id bigint UNIQUE NOT NULL REFERENCES accounts ON DELETE CASCADE
);

-- Explicit enrollment of a Development project must be done once by the
-- operator; no per-version or per-account SQL is needed after enrollment.
CREATE TABLE development_bridge_projects (
 game text PRIMARY KEY REFERENCES developer_projects(game) ON DELETE CASCADE,
 enabled boolean NOT NULL DEFAULT false
);
