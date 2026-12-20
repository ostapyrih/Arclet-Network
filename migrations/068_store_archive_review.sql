-- Immutable dispatch sizing repeated from the authenticated native archive.
-- Existing small/listing reviews and old Testers authorization remain unchanged.
ALTER TABLE developer_submissions
 ADD COLUMN archive_source_bytes bigint,
 ADD COLUMN archive_final_bytes bigint,
 ADD CHECK (
  (archive_source_bytes IS NULL AND archive_final_bytes IS NULL) OR
  (NOT listing_only AND archive_source_bytes IS NOT NULL AND archive_final_bytes IS NOT NULL
   AND archive_source_bytes BETWEEN 104857601 AND 134217728
   AND archive_final_bytes BETWEEN archive_source_bytes AND 134217728
   AND archive_final_bytes IN (archive_source_bytes, archive_source_bytes+128))
 );
