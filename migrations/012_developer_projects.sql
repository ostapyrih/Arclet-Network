CREATE TABLE developer_projects (
 game text PRIMARY KEY CHECK(game ~ '^[a-z0-9][a-z0-9_-]{0,26}$'),
 owner_id bigint NOT NULL REFERENCES accounts,
 title text NOT NULL,
 description text NOT NULL DEFAULT '',
 title_en text NOT NULL DEFAULT '',
 description_en text NOT NULL DEFAULT '',
 assets jsonb NOT NULL DEFAULT '{}',
 updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE developer_reviewers (
 account_id bigint PRIMARY KEY REFERENCES accounts ON DELETE CASCADE
);

CREATE TABLE developer_builds (
 project text NOT NULL REFERENCES developer_projects(game),
 sha512 text NOT NULL CHECK(length(sha512)=128),
 version integer NOT NULL CHECK(version BETWEEN 0 AND 16777215),
 bytes integer NOT NULL CHECK(bytes BETWEEN 1 AND 2097152),
 architectures text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(project,sha512)
);

CREATE TABLE developer_submissions (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 project text NOT NULL,
 sha512 text NOT NULL,
 title text NOT NULL,
 description text NOT NULL,
 title_en text NOT NULL,
 description_en text NOT NULL,
 assets jsonb NOT NULL,
 status text NOT NULL DEFAULT 'review' CHECK(status IN ('review','changes','approved','published')),
 submitted_at timestamptz NOT NULL DEFAULT now(),
 reviewer_id bigint REFERENCES accounts,
 comment text NOT NULL DEFAULT '',
 decided_at timestamptz,
 dispatch_at timestamptz,
 workflow_run bigint,
 workflow_failed boolean NOT NULL DEFAULT false,
 FOREIGN KEY(project,sha512) REFERENCES developer_builds(project,sha512)
);
CREATE UNIQUE INDEX developer_one_open_review ON developer_submissions(project) WHERE status IN ('review','approved');

CREATE TABLE developer_testers (
 project text NOT NULL REFERENCES developer_projects(game) ON DELETE CASCADE,
 account_id bigint NOT NULL REFERENCES accounts ON DELETE CASCADE,
 PRIMARY KEY(project,account_id)
);
