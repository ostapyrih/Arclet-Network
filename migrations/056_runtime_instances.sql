-- Each Network deployment already separates Development from Production.
-- Instance identities and desired state are durable; game state is not stored here.
CREATE TABLE runtime_templates (
 game text NOT NULL REFERENCES developer_projects(game) ON DELETE CASCADE,
 name text NOT NULL CHECK(octet_length(name) BETWEEN 1 AND 24),
 version integer NOT NULL,
 seats smallint NOT NULL CHECK(seats BETWEEN 1 AND 32),
 limit_instances smallint NOT NULL CHECK(limit_instances BETWEEN 1 AND 4),
 allow_players boolean NOT NULL DEFAULT false,
 autostart boolean NOT NULL DEFAULT false,
 always_on boolean NOT NULL DEFAULT false,
 idle_seconds int NOT NULL CHECK(idle_seconds BETWEEN 60 AND 3600),
 PRIMARY KEY(game,name),
 UNIQUE(game,name,version),
 FOREIGN KEY(game,version) REFERENCES session_policy(game,version)
);
CREATE TABLE runtime_instances (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 game text NOT NULL,
 template text NOT NULL,
 version int NOT NULL,
 instance_key text NOT NULL CHECK(octet_length(instance_key) BETWEEN 1 AND 64),
 desired text NOT NULL CHECK(desired IN ('running','sleep','stopped')),
 generation bigint NOT NULL DEFAULT 0,
 last_event text NOT NULL DEFAULT 'created',
 event_at timestamptz NOT NULL DEFAULT now(),
 retry_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(game,template,instance_key),
 FOREIGN KEY(game,template,version) REFERENCES runtime_templates(game,name,version) ON UPDATE CASCADE
);
CREATE INDEX runtime_reconcile ON runtime_instances(retry_at,id) WHERE desired='running';
CREATE TABLE runtime_instance_events (
 instance_id bigint NOT NULL REFERENCES runtime_instances(id) ON DELETE CASCADE,
 id bigint GENERATED ALWAYS AS IDENTITY,
 event text NOT NULL,
 occurred_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(instance_id,id)
);
