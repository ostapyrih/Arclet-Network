CREATE TABLE social_budget (
 account bigint PRIMARY KEY REFERENCES accounts,
 started timestamptz NOT NULL,
 used int NOT NULL
);
