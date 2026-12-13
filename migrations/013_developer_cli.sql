CREATE TABLE developer_cli_requests (
 ticket bytea PRIMARY KEY,
 code bytea NOT NULL UNIQUE,
 expires timestamptz NOT NULL DEFAULT now()+interval '5 minutes',
 account_id bigint REFERENCES accounts ON DELETE CASCADE,
 issued boolean NOT NULL DEFAULT false
);

CREATE TABLE developer_cli_tokens (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 digest bytea NOT NULL UNIQUE,
 account_id bigint NOT NULL REFERENCES accounts ON DELETE CASCADE,
 created_at timestamptz NOT NULL DEFAULT now(),
 expires timestamptz NOT NULL DEFAULT now()+interval '30 days'
);
CREATE INDEX developer_cli_tokens_account ON developer_cli_tokens(account_id);
