-- People who run Arclet. Reviewers keep their access; the first administrator is
-- named on the server with `/arclet admin NICK`, never by a migration.
CREATE TABLE staff (
 account_id bigint PRIMARY KEY REFERENCES accounts ON DELETE CASCADE,
 role text NOT NULL CHECK(role IN ('admin','reviewer')),
 added_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO staff(account_id,role) SELECT account_id,'reviewer' FROM developer_reviewers;
DROP TABLE developer_reviewers;

-- Names, not account ids: an entry outlives the account it is about.
CREATE TABLE staff_log (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 at timestamptz NOT NULL DEFAULT now(),
 actor text NOT NULL,
 action text NOT NULL,
 target text NOT NULL,
 detail text NOT NULL DEFAULT ''
);
