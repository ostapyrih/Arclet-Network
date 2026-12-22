-- Finds earlier installations of the same physical console when it syncs.
CREATE INDEX console_owner_serial ON consoles(owner_id,serial) WHERE serial IS NOT NULL;
