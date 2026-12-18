-- The preceding Network release stopped all reads and writes to this table.
-- Do not cascade: an unexpected dependency must abort this migration.
-- This does not touch Sessions policy, Cloud Data, Save Backups or Runtime.
SET LOCAL lock_timeout = '5s';
DROP TABLE IF EXISTS public.session_saves;
