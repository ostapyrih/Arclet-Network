CREATE TABLE developer_sdk_images (
 game text NOT NULL REFERENCES developer_projects(game) ON DELETE CASCADE,
 filename text NOT NULL,
 PRIMARY KEY (game,filename)
);
