-- NULL means the export of an already registered module has not been checked.
ALTER TABLE match_modules ADD COLUMN IF NOT EXISTS rpc boolean;
