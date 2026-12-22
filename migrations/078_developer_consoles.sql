-- Development services answer only to a console that is in developer mode (it says so
-- itself, in its owner's session) and that its owner has not turned away on the site.
ALTER TABLE consoles ADD COLUMN developer_mode boolean NOT NULL DEFAULT false,
 ADD COLUMN developer_allowed boolean NOT NULL DEFAULT true;
