-- Isolated Development only. In ONE transaction with
-- server/internal/clouddata/local.sql, after the Dev credential schema.
-- Both pieces are opt-in; do not install as automatic migrations.
DO $guard$
BEGIN
 IF current_database() <> 'arclet_development'
    OR to_regclass('public.development_service_credentials') IS NULL
    OR to_regclass('public.development_service_bindings') IS NULL THEN
  RAISE EXCEPTION 'missing dedicated Development identity database';
 END IF;
END;
$guard$;
ALTER TABLE arclet_cloud_data.cd_collections
 ADD CHECK(environment='development'),
 ADD FOREIGN KEY(game) REFERENCES public.developer_projects(game);
ALTER TABLE arclet_cloud_data.cd_objects
 ADD FOREIGN KEY(owner_id) REFERENCES public.accounts ON DELETE CASCADE;

-- Only the trusted build control plane may opt in an exact package.
-- No automatic grant based on developer claims, registration or pairing.
CREATE TABLE arclet_cloud_data.dev_access (
 game text NOT NULL,
 version int NOT NULL CHECK(version BETWEEN 0 AND 16777215),
 sha512 text NOT NULL CHECK(sha512 ~ '^[0-9a-f]{128}$'),
 can_database boolean NOT NULL DEFAULT false,
 can_files boolean NOT NULL DEFAULT false,
 PRIMARY KEY(game,version,sha512),
 FOREIGN KEY(game,sha512) REFERENCES public.developer_builds(project,sha512) ON DELETE CASCADE
);
