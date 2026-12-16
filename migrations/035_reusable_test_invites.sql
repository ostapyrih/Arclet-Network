-- Existing membership is unaffected. Never enlarge the scope of any old,
-- single-use link: nullable expiry distinguishes newly created reusable links.
ALTER TABLE developer_test_invites ALTER COLUMN expires_at DROP NOT NULL;
UPDATE developer_test_invites SET revoked_at=statement_timestamp()
 WHERE expires_at IS NOT NULL AND revoked_at IS NULL AND redeemed_at IS NULL;
DROP INDEX developer_test_invites_active;
CREATE INDEX developer_test_invites_reusable ON developer_test_invites(project)
 WHERE revoked_at IS NULL AND expires_at IS NULL AND redeemed_at IS NULL;

-- Removing a member revokes their ability to rejoin using a copied bearer
-- link. Only the owner adding that account explicitly clears this block.
CREATE TABLE developer_test_link_blocks (
 project text NOT NULL REFERENCES developer_projects(game) ON DELETE CASCADE,
 account_id bigint NOT NULL REFERENCES accounts ON DELETE CASCADE,
 PRIMARY KEY (project,account_id)
);
