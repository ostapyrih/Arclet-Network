ALTER TABLE developer_projects ADD COLUMN listing_removed_assets text[] NOT NULL DEFAULT '{}';

ALTER TABLE developer_submissions
 ADD COLUMN listing_only boolean NOT NULL DEFAULT false,
 ADD COLUMN removed_assets text[] NOT NULL DEFAULT '{}',
 ALTER COLUMN sha512 DROP NOT NULL,
 ADD FOREIGN KEY (project) REFERENCES developer_projects(game),
 ADD CHECK (listing_only = (sha512 IS NULL));

DROP INDEX developer_one_open_review;
CREATE UNIQUE INDEX developer_one_open_review ON developer_submissions(project)
 WHERE status='review' OR (status='approved' AND (NOT listing_only OR dispatch_at IS NOT NULL));
