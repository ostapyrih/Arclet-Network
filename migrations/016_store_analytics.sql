CREATE TABLE store_downloads_daily (
 game text NOT NULL,
 day date NOT NULL,
 installs bigint NOT NULL,
 updates bigint NOT NULL,
 PRIMARY KEY (game, day)
);

CREATE INDEX activity_game_period ON activity(game, created) INCLUDE (player);
