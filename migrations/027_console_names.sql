ALTER TABLE consoles ADD COLUMN name text NOT NULL DEFAULT ''
 CHECK (octet_length(name) <= 48);
