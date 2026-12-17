-- Isolated candidate only. Not a numbered Arclet migration.
-- Create policy rows via an authenticated control plane, never from a game.
CREATE SCHEMA arclet_cloud_data;
REVOKE ALL ON SCHEMA arclet_cloud_data FROM PUBLIC;
CREATE TABLE arclet_cloud_data.cd_collections (
  environment text NOT NULL CHECK(environment IN ('development','production')),
  game text NOT NULL CHECK(game ~ '^[A-Za-z0-9_.-]{1,63}$'),
  name text NOT NULL CHECK(name ~ '^[A-Za-z0-9_-]{1,48}$'),
  kind text NOT NULL CHECK(kind IN ('database','files')),
  schema_version integer NOT NULL CHECK(schema_version > 0),
  read_acl text NOT NULL DEFAULT 'owner' CHECK(read_acl IN ('owner','public','server')),
  write_acl text NOT NULL DEFAULT 'owner' CHECK(write_acl IN ('owner','server')),
  owner_limit integer NOT NULL CHECK(owner_limit BETWEEN 1 AND 512),
  byte_limit bigint NOT NULL CHECK(byte_limit BETWEEN 1 AND 67108864),
  item_limit integer NOT NULL CHECK(item_limit BETWEEN 1 AND 16384),
  PRIMARY KEY(environment, game, name, kind),
  CHECK(read_acl <> 'server' OR write_acl = 'server')
);

CREATE TABLE arclet_cloud_data.cd_objects (
  environment text NOT NULL, game text NOT NULL, name text NOT NULL, kind text NOT NULL,
  owner_id bigint NOT NULL CHECK(owner_id > 0),
  key text NOT NULL CHECK(key ~ '^[A-Za-z0-9_-]{1,48}$'),
  schema_version integer NOT NULL CHECK(schema_version > 0),
  revision bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
  bytes integer NOT NULL CHECK(bytes > 0),
  document jsonb,
  sha256 bytea,
  PRIMARY KEY(environment,game,name,kind,owner_id,key),
  FOREIGN KEY(environment,game,name,kind) REFERENCES arclet_cloud_data.cd_collections,
  CHECK((kind='database' AND document IS NOT NULL AND jsonb_typeof(document)='object'
           AND bytes <= 4096 AND sha256 IS NULL)
    OR (kind='files' AND document IS NULL AND bytes <= 1048576 AND sha256 IS NOT NULL
           AND octet_length(sha256)=32))
);

-- Local test object backend, not a bucket or a public download route.
-- Versions are immutable. Replacing/deleting a row atomically retires its blocks.
CREATE TABLE arclet_cloud_data.cd_local_blocks (
  revision bigint NOT NULL REFERENCES arclet_cloud_data.cd_objects(revision) ON DELETE CASCADE,
  ordinal integer NOT NULL CHECK(ordinal BETWEEN 0 AND 63),
  payload bytea NOT NULL CHECK(octet_length(payload) BETWEEN 1 AND 16384),
  PRIMARY KEY(revision,ordinal)
);
