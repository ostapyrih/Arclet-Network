-- Deploy the schema-independent API first. The migration runner wraps this
-- entire file and its ledger entry in one transaction. NOWAIT refuses to
-- queue behind an old reader or concurrent writer; retry after verifying
-- that only the new API is running.
LOCK TABLE developer_large_build_chunks IN ACCESS EXCLUSIVE MODE NOWAIT;
DO $$
BEGIN
 IF EXISTS (SELECT 1 FROM developer_large_build_chunks) THEN
  RAISE EXCEPTION 'developer_large_build_chunks is not empty; refusing to remove its payloads';
 END IF;
END
$$;
DROP TABLE developer_large_build_chunks RESTRICT;
