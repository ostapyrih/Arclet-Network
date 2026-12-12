CREATE TABLE accounts (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    nick text NOT NULL CHECK (nick ~ '^[A-Za-z0-9_]{3,20}$'),
    email text,
    salt bytea NOT NULL,
    password_hash bytea NOT NULL,
    recovery_hash bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX nick_folded ON accounts(lower(nick));

-- Only the console knows the random installation key. The server sees its hash.
CREATE TABLE consoles (
    device bytea PRIMARY KEY,
    owner_id bigint NOT NULL REFERENCES accounts
);
CREATE TABLE profile_links (
    device bytea REFERENCES consoles,
    slot smallint CHECK (slot BETWEEN 0 AND 3),
    account_id bigint NOT NULL REFERENCES accounts,
    PRIMARY KEY(device,slot),
    UNIQUE(device,account_id)
);
CREATE TABLE sessions (
    digest bytea PRIMARY KEY,
    account_id bigint NOT NULL REFERENCES accounts,
    device bytea,
    slot smallint,
    expires timestamptz NOT NULL,
    CHECK ((device IS NULL) = (slot IS NULL)),
    FOREIGN KEY(device,slot) REFERENCES profile_links,
    UNIQUE (device,slot)
);
CREATE INDEX session_account ON sessions(account_id);
CREATE TABLE pair_requests (
    ticket bytea PRIMARY KEY,
    code_hash bytea UNIQUE NOT NULL,
    device bytea NOT NULL,
    slot smallint NOT NULL CHECK (slot BETWEEN 0 AND 3),
    approved_by bigint REFERENCES accounts,
    expires timestamptz NOT NULL DEFAULT now() + interval '5 minutes',
    UNIQUE(device,slot)
);
