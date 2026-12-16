-- Keep membership, but do not expose old private drafts by default.
ALTER TABLE developer_builds ADD COLUMN test_shared boolean NOT NULL DEFAULT false;

CREATE TABLE developer_test_invites (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 project text NOT NULL REFERENCES developer_projects(game) ON DELETE CASCADE,
 token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash)=32),
 expires_at timestamptz NOT NULL,
 revoked_at timestamptz,
 redeemed_at timestamptz,
 redeemed_by bigint REFERENCES accounts ON DELETE SET NULL,
 CHECK (revoked_at IS NULL OR redeemed_at IS NULL),
 CHECK (redeemed_by IS NULL OR redeemed_at IS NOT NULL)
);
CREATE INDEX developer_test_invites_active ON developer_test_invites(project, expires_at)
 WHERE revoked_at IS NULL AND redeemed_at IS NULL;
