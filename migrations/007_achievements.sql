CREATE SEQUENCE achievement_revision;
CREATE TABLE achievements (
 account_id bigint NOT NULL REFERENCES accounts,
 game text NOT NULL,
 code text NOT NULL,
 title text NOT NULL,
 goal integer NOT NULL CHECK(goal > 0),
 progress integer NOT NULL CHECK(progress BETWEEN 0 AND goal),
 revision bigint NOT NULL DEFAULT nextval('achievement_revision'),
 PRIMARY KEY(account_id,game,code)
);
CREATE INDEX achievement_feed ON achievements(account_id,revision);
