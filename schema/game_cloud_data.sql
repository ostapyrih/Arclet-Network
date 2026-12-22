-- Opt-in same-server game Database and Files; not an automatic migration.
-- Apply once to the Arclet primary in one transaction after verified backup.
DO $guard$
BEGIN
 IF current_database() <> 'arclet'
    OR to_regclass('public.developer_builds') IS NULL
    OR to_regclass('public.sessions') IS NULL THEN
  RAISE EXCEPTION 'expected the Arclet primary database';
 END IF;
END;
$guard$;
CREATE SCHEMA arclet_game_cloud;
REVOKE ALL ON SCHEMA arclet_game_cloud FROM PUBLIC;

CREATE TABLE arclet_game_cloud.game_access (
 environment text NOT NULL CHECK(environment IN ('development','testers','production')),
 game text NOT NULL REFERENCES public.developer_projects(game),
 enabled boolean NOT NULL DEFAULT false,
 epoch bigint NOT NULL DEFAULT 0 CHECK(epoch>=0),
 files_enabled boolean NOT NULL DEFAULT false,
 files_epoch bigint NOT NULL DEFAULT 0 CHECK(files_epoch>=0),
 -- An operator raises a large game's volume here; NULL is the default.
 volume bigint CHECK(volume>0),
 files_volume bigint CHECK(files_volume>0),
 PRIMARY KEY(environment,game)
);
CREATE TABLE arclet_game_cloud.cd_collections (
 environment text NOT NULL, game text NOT NULL,
 name text NOT NULL CHECK(name ~ '^[A-Za-z0-9_-]{1,48}$'),
 kind text NOT NULL CHECK(kind IN ('database','files')),
 schema_version integer NOT NULL CHECK(schema_version=1),
 read_acl text NOT NULL DEFAULT 'owner' CHECK(read_acl='owner'),
 write_acl text NOT NULL DEFAULT 'owner' CHECK(write_acl='owner'),
 shared boolean NOT NULL DEFAULT false,
 access_rules jsonb,
 rules_revision bigint NOT NULL DEFAULT 0 CHECK (rules_revision >= 0),
 CONSTRAINT cd_rules_shape CHECK (access_rules IS NULL OR (jsonb_typeof(access_rules)='object' AND octet_length(access_rules::text)<=8192)),
 CONSTRAINT cd_files_need_rules CHECK (kind<>'files' OR access_rules IS NOT NULL),
 CONSTRAINT cd_shared_needs_rules CHECK (NOT shared OR access_rules IS NOT NULL),
 used_bytes bigint NOT NULL DEFAULT 0 CHECK(used_bytes>=0),
 used_items bigint NOT NULL DEFAULT 0 CHECK(used_items>=0),
 FOREIGN KEY(environment,game) REFERENCES arclet_game_cloud.game_access,
 PRIMARY KEY(environment,game,name,kind)
);
CREATE TABLE arclet_game_cloud.cd_objects (
 environment text NOT NULL, game text NOT NULL, name text NOT NULL, kind text NOT NULL,
 owner_id bigint REFERENCES public.accounts ON DELETE CASCADE,
 key text NOT NULL CHECK(key ~ '^[A-Za-z0-9_-]{1,48}$'),
 schema_version integer NOT NULL CHECK(schema_version=1),
 revision bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
 bytes integer NOT NULL,
 document jsonb,
 sha256 bytea,
 CONSTRAINT cd_objects_kind_payload CHECK
    ((kind='database' AND bytes BETWEEN 1 AND 65536 AND document IS NOT NULL
      AND jsonb_typeof(document)='object' AND sha256 IS NULL)
    OR (kind='files' AND bytes BETWEEN 1 AND 8388608 AND document IS NULL
      AND sha256 IS NOT NULL AND octet_length(sha256)=32)),
 CONSTRAINT cd_object_scope_key UNIQUE NULLS NOT DISTINCT (environment,game,name,kind,owner_id,key),
 FOREIGN KEY(environment,game,name,kind) REFERENCES arclet_game_cloud.cd_collections
);
CREATE TABLE arclet_game_cloud.cd_local_blocks (
 revision bigint NOT NULL REFERENCES arclet_game_cloud.cd_objects(revision) ON DELETE CASCADE,
 ordinal smallint NOT NULL CHECK(ordinal BETWEEN 0 AND 511),
 payload bytea NOT NULL CHECK(octet_length(payload) BETWEEN 1 AND 16384),
 PRIMARY KEY(revision,ordinal)
);
CREATE TABLE arclet_game_cloud.game_leases (
 lease bytea NOT NULL UNIQUE CHECK(length(lease)=32),
 session bytea NOT NULL REFERENCES public.sessions(digest) ON DELETE CASCADE,
 kind text NOT NULL DEFAULT 'database' CHECK(kind IN ('database','files')),
 PRIMARY KEY(session,kind),
 environment text NOT NULL, game text NOT NULL,
 epoch bigint NOT NULL CHECK(epoch>=0),
 version integer NOT NULL CHECK(version BETWEEN 1 AND 16777215),
 sha512 text NOT NULL CHECK(sha512 ~ '^[0-9a-f]{128}$'),
 private_sha512 text NOT NULL CHECK(private_sha512 ~ '^[0-9a-f]{128}$'),
 review bigint REFERENCES public.developer_submissions(id) ON DELETE CASCADE,
 job bigint REFERENCES public.commands(id) ON DELETE CASCADE,
 valid_until timestamptz NOT NULL,
 FOREIGN KEY(environment,game) REFERENCES arclet_game_cloud.game_access,
 CHECK ((environment='production' AND review IS NOT NULL AND job IS NULL)
 OR (environment='testers' AND review IS NULL AND job IS NOT NULL AND sha512=private_sha512)
 OR (environment='development' AND review IS NULL AND job IS NULL AND sha512=private_sha512))
);

CREATE TABLE IF NOT EXISTS arclet_game_cloud.module_receipts (
  environment text NOT NULL, game text NOT NULL,
  build text NOT NULL CHECK(build ~ '^[0-9a-f]{128}$'),
  account_id bigint NOT NULL REFERENCES accounts ON DELETE CASCADE,
  nonce text NOT NULL CHECK(nonce ~ '^[0-9a-f]{32}$'),
  fingerprint bytea NOT NULL CHECK(octet_length(fingerprint)=32),
  response bytea NOT NULL CHECK(octet_length(response) BETWEEN 1 AND 2048),
  created timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY(environment,game,build,account_id,nonce),
  FOREIGN KEY(environment,game) REFERENCES arclet_game_cloud.game_access
 );

-- Collection totals follow their objects.
CREATE FUNCTION arclet_game_cloud.count_objects() RETURNS trigger LANGUAGE plpgsql AS $count$
DECLARE
 n integer := CASE WHEN TG_OP='INSERT' THEN 1 ELSE -1 END;
BEGIN
 UPDATE arclet_game_cloud.cd_collections c SET used_bytes=used_bytes+n*o.bytes,used_items=used_items+n*o.items
  FROM (SELECT environment,game,name,kind,sum(bytes)::bigint AS bytes,count(*) AS items
        FROM changed GROUP BY environment,game,name,kind) o
  WHERE (c.environment,c.game,c.name,c.kind)=(o.environment,o.game,o.name,o.kind);
 RETURN NULL;
END;
$count$;
CREATE TRIGGER count_inserted AFTER INSERT ON arclet_game_cloud.cd_objects
 REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION arclet_game_cloud.count_objects();
CREATE TRIGGER count_deleted AFTER DELETE ON arclet_game_cloud.cd_objects
 REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION arclet_game_cloud.count_objects();
CREATE INDEX cd_objects_player ON arclet_game_cloud.cd_objects(owner_id,environment,game,kind) INCLUDE (bytes);
CREATE INDEX module_receipts_created ON arclet_game_cloud.module_receipts(created);
