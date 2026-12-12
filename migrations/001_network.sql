CREATE TABLE network_protocol (
  version integer PRIMARY KEY CHECK (version > 0),
  enabled boolean NOT NULL DEFAULT true
);
INSERT INTO network_protocol(version) VALUES (1);
