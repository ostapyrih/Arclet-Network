#!/bin/bash
# Daily copy of the database and the player files. Install as a root-owned
# program and run it from root's cron: see docs/server-data.md. The Store copy
# is left out, the API downloads it again.
set -euo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
source /etc/arclet-network/deploy.conf
: "${PROJECT_NAME:?}" "${DATA_DIR:?}"
[[ "$DATA_DIR" = /* ]]
keep=14
out="$DATA_DIR/backups"
install -d -m 700 "$out"
exec 9>/run/lock/arclet-network-backup.lock
flock -n 9

db=$(docker ps -q --filter "label=com.docker.compose.project=$PROJECT_NAME" --filter label=com.docker.compose.service=db)
[[ -n "$db" ]] || { echo 'PostgreSQL is not running; nothing was copied.' >&2; exit 1; }
day=$(date -u +%Y-%m-%d)
trap 'rm -f "$out/.new.dump" "$out/.new.tar.gz"' EXIT
# The database first: every file its rows name already exists, and removed
# files stay in files/trash for two weeks.
docker exec "$db" pg_dump -U arclet -Fc arclet > "$out/.new.dump"
docker exec -i "$db" pg_restore --list < "$out/.new.dump" > /dev/null
tar -C "$DATA_DIR" --exclude='files/new-*' --warning=no-file-changed --warning=no-file-removed -czf "$out/.new.tar.gz" files || (($? == 1))
mv "$out/.new.dump" "$out/arclet-$day.dump"
mv "$out/.new.tar.gz" "$out/files-$day.tar.gz"
for kind in 'arclet-*.dump' 'files-*.tar.gz'; do
  find "$out" -maxdepth 1 -type f -name "$kind" | sort -r | tail -n +$((keep + 1)) | xargs -r rm --
done
