ALTER TABLE activity ADD COLUMN title text NOT NULL DEFAULT '';

-- Recover older names from each player's linked console inventories.
WITH titles AS (
 SELECT DISTINCT ON (p.account_id, item.key)
        p.account_id, item.key AS game, item.value AS title
 FROM profile_links p JOIN consoles c USING (device)
 CROSS JOIN LATERAL jsonb_each_text(c.game_titles) item
 WHERE item.value <> ''
 ORDER BY p.account_id, item.key, c.seen DESC NULLS LAST, c.number
)
UPDATE activity a SET title = t.title
FROM titles t WHERE a.player = t.account_id AND a.game = t.game;
