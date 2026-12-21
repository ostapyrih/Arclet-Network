-- One .arcb source package per (game, version). Every console binary is a
-- separately built, inspected and signed-for result of those exact sources.
CREATE TABLE developer_releases (
 project text NOT NULL REFERENCES developer_projects(game),
 version integer NOT NULL CHECK(version BETWEEN 1 AND 16777215),
 source_digest text NOT NULL CHECK(source_digest ~ '^[0-9a-f]{128}$'),
 source_bytes integer NOT NULL CHECK(source_bytes > 0),
 sdk text NOT NULL,
 declarations jsonb NOT NULL CHECK(jsonb_typeof(declarations)='array'),
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(project,version),
 UNIQUE(project,source_digest)
);

-- Builds made before this migration were uploaded as finished packages: their
-- own digest stays their release identity.
ALTER TABLE developer_builds
 ADD COLUMN source_digest text,
 ADD COLUMN target text CHECK(target IN ('esp32','esp32s3')),
 ADD COLUMN release_digest text NOT NULL GENERATED ALWAYS AS (coalesce(source_digest,sha512)) STORED,
 ADD CHECK((source_digest IS NULL)=(target IS NULL)),
 ADD FOREIGN KEY(project,source_digest) REFERENCES developer_releases(project,source_digest),
 ADD UNIQUE(project,source_digest,target);
CREATE INDEX developer_builds_release ON developer_builds(project,release_digest);

CREATE TABLE developer_release_targets (
 project text NOT NULL,
 version integer NOT NULL,
 target text NOT NULL CHECK(target IN ('esp32','esp32s3')),
 status text NOT NULL DEFAULT 'queued' CHECK(status IN ('queued','building','built','failed')),
 attempt integer NOT NULL DEFAULT 1 CHECK(attempt > 0),
 changed_at timestamptz NOT NULL DEFAULT now(),
 error text NOT NULL DEFAULT '',
 compiler text NOT NULL DEFAULT '',
 sha512 text,
 PRIMARY KEY(project,version,target),
 FOREIGN KEY(project,version) REFERENCES developer_releases(project,version),
 FOREIGN KEY(project,sha512) REFERENCES developer_builds(project,sha512),
 CHECK((status='built')=(sha512 IS NOT NULL)),
 CHECK((status='failed')=(error<>''))
);
CREATE INDEX developer_release_targets_open ON developer_release_targets(changed_at)
 WHERE status IN ('queued','building');

-- A review names the release and freezes the exact binaries it approves. A
-- target built later needs its own review.
ALTER TABLE developer_submissions DROP CONSTRAINT developer_submissions_project_sha512_fkey;
CREATE TABLE developer_submission_builds (
 submission_id bigint NOT NULL REFERENCES developer_submissions(id) ON DELETE CASCADE,
 project text NOT NULL,
 sha512 text NOT NULL,
 PRIMARY KEY(submission_id,sha512),
 FOREIGN KEY(project,sha512) REFERENCES developer_builds(project,sha512) ON DELETE CASCADE
);
CREATE INDEX developer_submission_builds_build ON developer_submission_builds(project,sha512);
INSERT INTO developer_submission_builds
 SELECT id,project,sha512 FROM developer_submissions WHERE NOT listing_only;

CREATE FUNCTION freeze_review_builds() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT NEW.listing_only THEN
  INSERT INTO developer_submission_builds
   SELECT NEW.id,b.project,b.sha512 FROM developer_builds b
   WHERE b.project=NEW.project AND b.release_digest=NEW.sha512;
  IF NOT FOUND THEN
   RAISE foreign_key_violation USING MESSAGE='a review needs at least one build of its release';
  END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER freeze_review_builds
AFTER INSERT ON developer_submissions FOR EACH ROW EXECUTE FUNCTION freeze_review_builds();

CREATE OR REPLACE FUNCTION freeze_review_achievement_declarations() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT NEW.listing_only THEN
  INSERT INTO developer_review_achievement_declarations(submission_id,declarations)
  SELECT NEW.id,d.declarations FROM developer_build_achievement_declarations d
  JOIN developer_builds b USING(project,sha512)
  WHERE b.project=NEW.project AND b.release_digest=NEW.sha512 LIMIT 1;
 END IF;
 RETURN NEW;
END $$;

-- A Store launch is bound to its release, not to one binary. Every use still
-- rechecks the published review, so the lease needs no build reference.
DO $$ BEGIN
 IF to_regclass('arclet_game_cloud.game_leases') IS NOT NULL THEN
  ALTER TABLE arclet_game_cloud.game_leases DROP CONSTRAINT IF EXISTS game_leases_game_private_sha512_fkey;
 END IF;
END $$;

-- The console reports which binaries it runs, so a test gets the right one.
ALTER TABLE consoles ADD COLUMN target text CHECK(target IN ('esp32','esp32s3'));
