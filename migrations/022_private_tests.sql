ALTER TABLE commands DROP CONSTRAINT commands_operation_check,
 ADD CHECK(operation IN ('install','update','remove','import','test')),
 ADD COLUMN build_hash text;
CREATE TABLE development_modules (
 game text NOT NULL, version integer NOT NULL, sha512 text NOT NULL,
 PRIMARY KEY(game,version),FOREIGN KEY(game,sha512) REFERENCES developer_builds(project,sha512)
);
