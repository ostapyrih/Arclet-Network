ALTER TABLE consoles ADD COLUMN game_titles jsonb NOT NULL DEFAULT '{}';
ALTER TABLE commands ADD COLUMN title text NOT NULL DEFAULT '';

-- Older firmware reported only the ID of already-installed Java suites.
UPDATE consoles SET game_titles = jsonb_build_object('java-78db176235bd6f73', 'Bounce')
 WHERE games ? 'java-78db176235bd6f73';
