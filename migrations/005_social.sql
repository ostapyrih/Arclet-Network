ALTER TABLE accounts ADD COLUMN avatar text NOT NULL DEFAULT '0',
 ADD COLUMN presence text NOT NULL DEFAULT 'online',
 ADD COLUMN active_at timestamptz, ADD COLUMN playing text NOT NULL DEFAULT '',
 ADD COLUMN started timestamptz;
CREATE TABLE connections (
 sender bigint REFERENCES accounts, recipient bigint REFERENCES accounts,
 accepted boolean NOT NULL DEFAULT false, CHECK(sender<>recipient)
);
CREATE UNIQUE INDEX one_connection ON connections(least(sender,recipient),greatest(sender,recipient));
CREATE INDEX incoming_requests ON connections(recipient);
CREATE INDEX outgoing_requests ON connections(sender);
CREATE TABLE blocks (
 actor bigint REFERENCES accounts, target bigint REFERENCES accounts,
 PRIMARY KEY(actor,target), CHECK(actor<>target)
);
CREATE TABLE social_reports (
 actor bigint REFERENCES accounts, target bigint REFERENCES accounts,
 reason text NOT NULL, created timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE messages (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 sender bigint REFERENCES accounts, recipient bigint REFERENCES accounts,
 body text NOT NULL, game text NOT NULL DEFAULT '',
 created timestamptz NOT NULL DEFAULT now(), seen boolean NOT NULL DEFAULT false,
 CHECK(sender<>recipient)
);
CREATE INDEX dialog_messages ON messages(least(sender,recipient),greatest(sender,recipient),id DESC);
CREATE INDEX unread_messages ON messages(recipient,sender) WHERE NOT seen;
CREATE TABLE activity (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 player bigint REFERENCES accounts, game text NOT NULL,
 created timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX recent_games ON activity(player,id DESC);
