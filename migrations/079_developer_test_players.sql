-- Players a developer uses on Studio's virtual consoles instead of registering accounts.
-- Development of the owner's own projects only: nobody signs in to them, finds them or
-- plays a Store or Testers build with them.
CREATE TABLE developer_test_players (
  owner_id bigint NOT NULL REFERENCES accounts ON DELETE CASCADE,
  number smallint NOT NULL CHECK (number BETWEEN 1 AND 4),
  account_id bigint NOT NULL UNIQUE REFERENCES accounts ON DELETE CASCADE,
  PRIMARY KEY (owner_id, number),
  CHECK (account_id <> owner_id)
);
