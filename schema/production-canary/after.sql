-- Apply only with before.sql and exact server/internal/clouddata/local.sql in ONE
-- explicitly reviewed transaction. No project, grant, record, user or enable flag
-- is created by this DDL. It must not be used by a Development deployment.
CREATE TABLE arclet_cloud_data.production_native_probe (
 singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
 game text NOT NULL CHECK (game='cloud-db-canary'),
 version int NOT NULL CHECK (version BETWEEN 0 AND 16777215),
 sha512 text NOT NULL CHECK (sha512 ~ '^[0-9a-f]{128}$'),
 account_id bigint NOT NULL REFERENCES public.accounts(id),
 enabled boolean NOT NULL DEFAULT false,
 expires timestamptz NOT NULL,
 FOREIGN KEY(game,sha512) REFERENCES public.developer_builds(project,sha512)
);
REVOKE ALL ON arclet_cloud_data.production_native_probe FROM PUBLIC;
