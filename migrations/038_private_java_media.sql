ALTER TABLE commands ADD COLUMN java_icon bytea CHECK (octet_length(java_icon)=256),
 ADD COLUMN java_cover bytea CHECK (octet_length(java_cover) BETWEEN 1 AND 262144);

CREATE TABLE java_private_media (
 device bytea NOT NULL REFERENCES consoles(device) ON DELETE CASCADE,
 owner_id bigint NOT NULL REFERENCES accounts ON DELETE CASCADE,
 game text NOT NULL CHECK (game ~ '^java-([0-9a-f]{8}|[0-9a-f]{16})$'),
 icon bytea CHECK (octet_length(icon)=256),
 cover bytea CHECK (octet_length(cover) BETWEEN 1 AND 262144),
 PRIMARY KEY(device,game),
 CHECK (icon IS NOT NULL OR cover IS NOT NULL)
);

-- Pending imports retain their media only until success or a terminal failure,
-- just like the existing raw package. On success the sync CTE copies it using
-- the authorized owner's pre-update job row.
CREATE OR REPLACE FUNCTION discard_package() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.state IN ('done','failed','cancelled','rejected') THEN
   NEW.package := NULL;
   NEW.java_icon := NULL;
   NEW.java_cover := NULL;
 END IF;
 RETURN NEW;
END $$;
