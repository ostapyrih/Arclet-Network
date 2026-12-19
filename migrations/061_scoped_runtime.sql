-- Exact-build namespace on the existing worker. Legacy rows remain unlabeled.
CREATE TABLE scoped_runtime_templates (
 game text NOT NULL REFERENCES developer_projects(game) ON DELETE CASCADE,
 name text NOT NULL CHECK(octet_length(name) BETWEEN 1 AND 24),
 version integer NOT NULL,
 seats smallint NOT NULL CHECK(seats BETWEEN 1 AND 32),
 limit_instances smallint NOT NULL CHECK(limit_instances BETWEEN 1 AND 4),
 allow_players boolean NOT NULL DEFAULT false,
 autostart boolean NOT NULL DEFAULT false,
 always_on boolean NOT NULL DEFAULT false,
 idle_seconds int NOT NULL CHECK(idle_seconds BETWEEN 60 AND 3600),
 environment text NOT NULL,
 build_sha512 text NOT NULL,
 PRIMARY KEY(game,environment,build_sha512,name),
 UNIQUE(game,environment,build_sha512,name,version),
 FOREIGN KEY(game,environment,build_sha512,version) REFERENCES service_builds(game,environment,build_sha512,version) ON DELETE CASCADE
);
CREATE TABLE scoped_runtime_instances (
 id bigint PRIMARY KEY DEFAULT nextval('runtime_instances_id_seq'),
 game text NOT NULL,
 template text NOT NULL,
 version int NOT NULL,
 instance_key text NOT NULL CHECK(octet_length(instance_key) BETWEEN 1 AND 64),
 desired text NOT NULL CHECK(desired IN ('running','sleep','stopped')),
 generation bigint NOT NULL DEFAULT 0,
 last_event text NOT NULL DEFAULT 'created',
 event_at timestamptz NOT NULL DEFAULT now(),
 retry_at timestamptz NOT NULL DEFAULT now(),
 environment text NOT NULL,
 build_sha512 text NOT NULL,
 UNIQUE(game,environment,build_sha512,template,instance_key),
 FOREIGN KEY(game,environment,build_sha512,template,version) REFERENCES scoped_runtime_templates(game,environment,build_sha512,name,version) ON DELETE CASCADE
);
CREATE INDEX scoped_runtime_reconcile ON scoped_runtime_instances(retry_at,id) WHERE desired='running';
CREATE TABLE scoped_runtime_instance_events (
 instance_id bigint NOT NULL REFERENCES scoped_runtime_instances(id) ON DELETE CASCADE,
 id bigint GENERATED ALWAYS AS IDENTITY,
 event text NOT NULL,
 occurred_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(instance_id,id)
);

-- Both per-digest and independently sampled realm rollups. A realm peak cannot
-- be computed by summing peaks of builds which did not overlap in time.
CREATE TABLE scoped_runtime_usage (
 game text NOT NULL REFERENCES developer_projects(game) ON DELETE CASCADE,
 environment text NOT NULL CHECK(environment IN ('production','testers','development')),
 build_sha512 text NOT NULL, version int NOT NULL,
 month date NOT NULL, series text NOT NULL,
 player_ns bigint NOT NULL, peak integer NOT NULL,
 ingress bigint NOT NULL, egress bigint NOT NULL, calls bigint NOT NULL, compute_ns bigint NOT NULL,
 CHECK ((build_sha512='' AND version=-1) OR (build_sha512 ~ '^[0-9a-f]{128}$' AND version BETWEEN 0 AND 16777215)),
 PRIMARY KEY(game,environment,build_sha512,month,series)
);
