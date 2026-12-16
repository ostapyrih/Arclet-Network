-- Profile display only. Do not rewrite historical rows or touch any reported
-- minutes, achievements, launches, saves, links or login state.
CREATE SEQUENCE profile_play_session_revision AS bigint;
ALTER TABLE play_sessions ADD COLUMN profile_revision bigint;
ALTER TABLE play_sessions ALTER COLUMN profile_revision SET DEFAULT nextval('profile_play_session_revision');
ALTER SEQUENCE profile_play_session_revision OWNED BY play_sessions.profile_revision;

CREATE TABLE profile_history_baselines (
 account_id bigint PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
 launch_id bigint NOT NULL CHECK (launch_id >= 0),
 session_revision bigint NOT NULL CHECK (session_revision >= 0)
);

CREATE TABLE profile_hidden_awards (
 account_id bigint NOT NULL REFERENCES profile_history_baselines(account_id) ON DELETE CASCADE,
 game text NOT NULL,
 code text NOT NULL,
 revision bigint NOT NULL CHECK (revision > 0),
 PRIMARY KEY(account_id,game,code)
);

CREATE VIEW profile_visible_awards AS
 SELECT a.* FROM achievements a WHERE NOT EXISTS (
  SELECT FROM profile_hidden_awards h
  WHERE h.account_id=a.account_id AND h.game=a.game AND h.code=a.code AND h.revision>=a.revision
 );

-- Operator-only, no HTTP surface. Verify the exact account twice, then lock it
-- in the same mode as the authenticated sync paths before taking watermarks.
CREATE FUNCTION profile_apply_history_baseline(p_account bigint,p_nick text,p_game text,p_code text)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
 target bigint;
 award_revision bigint;
BEGIN
 SELECT id INTO STRICT target FROM accounts
  WHERE id=p_account AND nick=p_nick FOR NO KEY UPDATE;
 SELECT revision INTO STRICT award_revision FROM achievements
  WHERE account_id=target AND game=p_game AND code=p_code;

 INSERT INTO profile_history_baselines(account_id,launch_id,session_revision)
 SELECT target,
  coalesce((SELECT max(id) FROM activity WHERE player=target),0),
  coalesce((SELECT max(profile_revision) FROM play_sessions WHERE player=target),0)
 ON CONFLICT(account_id) DO UPDATE SET
  launch_id=greatest(profile_history_baselines.launch_id,excluded.launch_id),
  session_revision=greatest(profile_history_baselines.session_revision,excluded.session_revision);

 INSERT INTO profile_hidden_awards(account_id,game,code,revision)
 VALUES(target,p_game,p_code,award_revision)
 ON CONFLICT(account_id,game,code) DO UPDATE SET revision=greatest(profile_hidden_awards.revision,excluded.revision);
END
$$;
REVOKE EXECUTE ON FUNCTION profile_apply_history_baseline(bigint,text,text,text) FROM PUBLIC;
