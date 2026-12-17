CREATE TABLE developer_achievement_publications (
 project text PRIMARY KEY REFERENCES developer_projects(game) ON DELETE CASCADE,
 submission_id bigint NOT NULL REFERENCES developer_review_achievement_declarations(submission_id),
 revision bigint NOT NULL CHECK (revision>0)
);
CREATE TABLE developer_published_achievement_presentation (
 project text NOT NULL REFERENCES developer_achievement_publications(project) ON DELETE CASCADE,
 code text NOT NULL,
 goal integer NOT NULL CHECK (goal>0),
 name_en text NOT NULL,
 name_uk text NOT NULL,
 description_en text NOT NULL,
 description_uk text NOT NULL,
 secret boolean NOT NULL,
 icon bytea,
 PRIMARY KEY(project,code)
);
-- A new binary (not a listing update) retires the previous presentation
-- until the owner publishes against its own approved declaration.
CREATE VIEW current_achievement_presentation AS
 SELECT a.* FROM developer_published_achievement_presentation a
 JOIN developer_achievement_publications p USING(project)
 WHERE NOT EXISTS (SELECT FROM developer_submissions s WHERE s.project=p.project
  AND s.id>p.submission_id AND s.status='published' AND NOT s.listing_only);

-- Remember retired spoilers so legacy profile-history rows cannot reveal the
-- title of a still-locked achievement once its release is superseded.
CREATE TABLE developer_secret_achievement_codes (
 project text NOT NULL REFERENCES developer_projects(game) ON DELETE CASCADE,
 code text NOT NULL,
 PRIMARY KEY(project,code)
);

-- Apply the exact same disclosure rule to the profile archive, recent badges
-- and earlier releases. Do not alter device sync data or history baselines.
CREATE VIEW profile_presentable_awards AS
 SELECT a.* FROM profile_visible_awards a
 WHERE NOT EXISTS (SELECT FROM developer_secret_achievement_codes k
                    WHERE k.project=a.game AND k.code=a.code)
    OR (a.progress=a.goal AND NOT EXISTS (
      SELECT FROM current_achievement_presentation p
      WHERE p.project=a.game AND p.code=a.code AND p.goal<>a.goal));
