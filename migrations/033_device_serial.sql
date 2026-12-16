-- Optional display identifier only. Never an account or installation key.
-- A full flash erase creates a new installation; it can have the same serial.
ALTER TABLE consoles ADD COLUMN serial text CHECK (
 serial ~ '^ARC(-[0-9A-HJKMNP-TV-Z]{4}){3}$'
);
