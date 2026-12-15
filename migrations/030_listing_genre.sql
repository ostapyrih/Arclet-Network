ALTER TABLE developer_projects ADD COLUMN genre text
 CHECK (genre IN ('action','adventure','arcade','puzzle','platformer','rpg','racing','simulation','sports','strategy','other'));

ALTER TABLE developer_submissions ADD COLUMN genre text
 CHECK (genre IN ('action','adventure','arcade','puzzle','platformer','rpg','racing','simulation','sports','strategy','other'));

-- Keep existing public games in their canonical category without creating a
-- new draft change. Do not assign a category to unpublished projects or alter
-- in-flight, frozen reviews.
UPDATE developer_projects SET genre=seed.genre
FROM (VALUES ('ardubreakout','arcade'),('arduventure','rpg'),
             ('microcity','simulation'),('tinydungeon','rpg')) seed(game,genre)
WHERE developer_projects.game=seed.game;

UPDATE developer_submissions SET genre=seed.genre
FROM (VALUES ('ardubreakout','arcade'),('arduventure','rpg'),
             ('microcity','simulation'),('tinydungeon','rpg')) seed(game,genre)
WHERE developer_submissions.project=seed.game AND status='published';
