-- Web presentation only. Existing firmware unlocks, sync cursors and profile
-- baselines are deliberately independent of these unpublished drafts.
CREATE TABLE developer_achievement_drafts (
 project text NOT NULL REFERENCES developer_projects(game) ON DELETE CASCADE,
 code text NOT NULL CHECK (code ~ '^[a-z][a-z0-9_]{0,23}$'),
 name_en text NOT NULL CHECK (octet_length(name_en) BETWEEN 1 AND 96),
 name_uk text NOT NULL CHECK (octet_length(name_uk) <= 96),
 description_en text NOT NULL CHECK (octet_length(description_en) <= 640),
 description_uk text NOT NULL CHECK (octet_length(description_uk) <= 640),
 secret boolean NOT NULL,
 goal integer NOT NULL CHECK (goal > 0),
 icon bytea CHECK (octet_length(icon) <= 294912),
 revision bigint NOT NULL CHECK (revision > 0),
 PRIMARY KEY (project, code)
);
