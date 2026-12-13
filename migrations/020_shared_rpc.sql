CREATE TABLE shared_rpc (
 game text NOT NULL, method text NOT NULL,
 value bytea NOT NULL CHECK(octet_length(value)<=128),
 PRIMARY KEY(game,method)
);
CREATE INDEX game_page ON game_records(game,owner_id,collection,revision);
CREATE INDEX cloud_usage ON cloud_saves(game);
