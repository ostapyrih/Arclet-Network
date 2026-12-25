#!/bin/sh
# Operator-only. Verify Store ownership independently before granting access.
set -eu
cd "$(dirname "$0")"
if [ "$#" -ne 3 ] || { [ "$1" != grant ] && [ "$1" != revoke ]; }; then
  echo 'Usage: ./developer-access.sh grant|revoke GAME_ID NICK' >&2
  exit 2
fi
docker compose exec -T db psql -U arclet -X -v ON_ERROR_STOP=1 -v op="$1" -v game="$2" -v nick="$3" <<'SQL'
SELECT id AS uid FROM accounts WHERE lower(nick)=lower(:'nick') \gset
SELECT :'op' = 'grant' AS granting \gset
\if :granting
INSERT INTO game_developers(account_id,game) VALUES(:uid,:'game') ON CONFLICT DO NOTHING;
\else
DELETE FROM game_developers WHERE account_id=:uid AND game=:'game';
\endif
SQL
