CREATE TABLE developer_review_achievement_presentation (
 submission_id bigint NOT NULL REFERENCES developer_review_achievement_declarations(submission_id) ON DELETE CASCADE,
 code text NOT NULL,
 goal integer NOT NULL CHECK (goal>0),
 name_en text NOT NULL,
 name_uk text NOT NULL,
 description_en text NOT NULL,
 description_uk text NOT NULL,
 secret boolean NOT NULL,
 icon bytea NOT NULL CHECK (octet_length(icon)>0),
 icon_mono bytea CHECK (octet_length(icon_mono)=32),
 icon_color bytea CHECK (octet_length(icon_color)=512),
 PRIMARY KEY(submission_id,code),
 CHECK (btrim(description_en)<>'' OR btrim(description_uk)<>'')
);

-- Approval alone is not public; install the reviewed snapshot only when
-- signed catalog reconciliation records this exact binary as published.
CREATE FUNCTION install_review_achievement_presentation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT EXISTS (SELECT FROM developer_review_achievement_presentation WHERE submission_id=NEW.id) THEN
  RETURN NEW;
 END IF;
 PERFORM 1 FROM developer_projects WHERE game=NEW.project FOR UPDATE;
 IF EXISTS (SELECT FROM developer_submissions WHERE project=NEW.project
             AND id>NEW.id AND status='published' AND NOT listing_only) THEN
  RETURN NEW;
 END IF;
 INSERT INTO developer_achievement_publications(project,submission_id,revision)
 VALUES(NEW.project,NEW.id,1)
 ON CONFLICT(project) DO UPDATE SET submission_id=excluded.submission_id,
  revision=developer_achievement_publications.revision+1;
 DELETE FROM developer_published_achievement_presentation WHERE project=NEW.project;
 INSERT INTO developer_published_achievement_presentation
 (project,code,goal,name_en,name_uk,description_en,description_uk,secret,icon,icon_mono,icon_color)
 SELECT NEW.project,code,goal,name_en,name_uk,description_en,description_uk,secret,icon,icon_mono,icon_color
 FROM developer_review_achievement_presentation WHERE submission_id=NEW.id;
 INSERT INTO developer_secret_achievement_codes(project,code)
 SELECT NEW.project,code FROM developer_review_achievement_presentation WHERE submission_id=NEW.id AND secret
 ON CONFLICT DO NOTHING;
 DELETE FROM developer_secret_achievement_codes k
 USING developer_review_achievement_presentation p
 WHERE k.project=NEW.project AND p.submission_id=NEW.id AND p.code=k.code AND NOT p.secret;
 RETURN NEW;
END $$;

CREATE TRIGGER install_review_achievement_presentation AFTER UPDATE OF status ON developer_submissions
 FOR EACH ROW WHEN (OLD.status='approved' AND NEW.status='published' AND NOT NEW.listing_only)
 EXECUTE FUNCTION install_review_achievement_presentation();
