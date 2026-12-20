-- Optional private native-build storage. Chunks are never queried without
-- first authenticating the build owner. The metadata and chunks commit together.
CREATE TABLE developer_large_build_chunks (
    project text NOT NULL,
    sha512 text NOT NULL,
    part int NOT NULL CHECK (part >= 0 AND part < 512),
    data bytea NOT NULL CHECK (octet_length(data) BETWEEN 1 AND 262144),
    PRIMARY KEY (project, sha512, part),
    FOREIGN KEY (project, sha512) REFERENCES developer_builds(project, sha512) ON DELETE CASCADE
);
