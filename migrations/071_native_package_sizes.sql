-- Store and private build metadata retain the complete unsigned ARC size.
-- GitHub Contents still enforces the separate 100 MiB provider limit.
ALTER TABLE developer_builds
 ALTER COLUMN bytes TYPE bigint,
 ADD CONSTRAINT developer_builds_arc_size CHECK (bytes BETWEEN 1 AND 4294967295);

ALTER TABLE developer_submissions
 DROP CONSTRAINT developer_submissions_check1,
 ADD CONSTRAINT developer_submissions_archive_arc_sizes CHECK (
  (archive_source_bytes IS NULL AND archive_final_bytes IS NULL) OR
  (NOT listing_only AND archive_source_bytes IS NOT NULL AND archive_final_bytes IS NOT NULL
   AND archive_source_bytes BETWEEN 104857601 AND 4294967295
   AND archive_final_bytes BETWEEN archive_source_bytes AND 4294967295
   AND archive_final_bytes IN (archive_source_bytes, archive_source_bytes+128))
 );
