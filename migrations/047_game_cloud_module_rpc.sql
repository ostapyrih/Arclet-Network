DO $module$
BEGIN
 IF to_regnamespace('arclet_game_cloud') IS NULL THEN
  RETURN;
 END IF;
 IF current_database() <> 'arclet' THEN
  RAISE EXCEPTION 'expected the provisioned Arclet game Database schema';
 END IF;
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
END;
$module$;
