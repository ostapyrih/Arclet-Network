-- Authorize the immutable hash only once, at upload. Legacy drafts have no
-- trustworthy signing time; sharing/reuploading the same bytes never renews it.
ALTER TABLE developer_builds
 ADD COLUMN test_signed_at timestamptz,
 ADD COLUMN test_expires_at timestamptz,
 ADD COLUMN test_permit bytea,
 ADD CHECK (
  (test_permit IS NULL AND test_signed_at IS NULL AND test_expires_at IS NULL)
  OR (test_permit IS NOT NULL AND test_signed_at IS NOT NULL AND test_expires_at IS NOT NULL
      AND octet_length(test_permit)=180
      AND test_expires_at>test_signed_at
      AND test_expires_at<=test_signed_at+interval '672 hours')
 );
