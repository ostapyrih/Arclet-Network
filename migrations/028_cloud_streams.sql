CREATE TABLE cloud_save_chunks (
  owner_id bigint NOT NULL REFERENCES accounts ON DELETE CASCADE,
  game text NOT NULL, revision bigint NOT NULL, offset_bytes bigint NOT NULL,
  value bytea NOT NULL CHECK (octet_length(value) BETWEEN 1 AND 4096),
  PRIMARY KEY (owner_id, game, revision, offset_bytes)
);

ALTER TABLE cloud_saves ADD COLUMN size_bytes bigint NOT NULL DEFAULT 0;
UPDATE cloud_saves SET size_bytes = octet_length(value);
INSERT INTO cloud_save_chunks (owner_id, game, revision, offset_bytes, value)
SELECT owner_id, game, revision, offset_bytes, substring(value FROM offset_bytes + 1 FOR 4096)
FROM cloud_saves CROSS JOIN LATERAL generate_series(0, octet_length(value) - 1, 4096) AS offsets(offset_bytes);
ALTER TABLE cloud_saves DROP COLUMN value, ALTER COLUMN size_bytes DROP DEFAULT;

CREATE TABLE cloud_save_uploads (
  owner_id bigint NOT NULL REFERENCES accounts ON DELETE CASCADE,
  game text NOT NULL, revision bigint NOT NULL, base_revision bigint NOT NULL,
  device text NOT NULL, checksum text NOT NULL, size_bytes bigint NOT NULL,
  received_bytes bigint NOT NULL DEFAULT 0,
  PRIMARY KEY (owner_id, game, device)
);
