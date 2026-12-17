-- A validated declaration is inseparable from the first upload of an exact
-- package. Existing uploads remain eligible for all previous release flows.
CREATE TABLE developer_build_achievement_declarations (
 project text NOT NULL,
 sha512 text NOT NULL,
 declarations jsonb NOT NULL CHECK (jsonb_typeof(declarations)='array'),
 PRIMARY KEY(project,sha512),
 FOREIGN KEY(project,sha512) REFERENCES developer_builds(project,sha512) ON DELETE CASCADE
);

CREATE TABLE developer_review_achievement_declarations (
 submission_id bigint PRIMARY KEY REFERENCES developer_submissions(id) ON DELETE CASCADE,
 declarations jsonb NOT NULL CHECK (jsonb_typeof(declarations)='array')
);

CREATE FUNCTION freeze_review_achievement_declarations() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT NEW.listing_only THEN
  INSERT INTO developer_review_achievement_declarations(submission_id,declarations)
  SELECT NEW.id,declarations FROM developer_build_achievement_declarations
  WHERE project=NEW.project AND sha512=NEW.sha512;
 END IF;
 RETURN NEW;
END $$;

CREATE TRIGGER freeze_review_achievement_declarations
AFTER INSERT ON developer_submissions FOR EACH ROW EXECUTE FUNCTION freeze_review_achievement_declarations();
