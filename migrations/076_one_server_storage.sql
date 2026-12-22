-- A game's server code has one storage, Cloud Database and Files. The separate
-- 128-byte RPC records never held player data outside of tests.
DROP TABLE rpc_receipts;
DROP TABLE shared_rpc;
DROP TABLE game_records;
-- These flags now mean the mailbox export of the current SDK.
UPDATE match_modules SET rpc=position('arc_cloud_rpc'::bytea in wasm)>0 WHERE wasm IS NOT NULL;
UPDATE service_builds SET rpc=coalesce(position('arc_cloud_rpc'::bytea in wasm)>0,false);
