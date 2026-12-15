#!/bin/bash
# Install as a root-owned forced-command entry point for the CI-only SSH key.
set -euo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin DOCKER_CONFIG=/root/.docker
unset DOCKER_HOST DOCKER_CONTEXT COMPOSE_FILE COMPOSE_PROJECT_NAME COMPOSE_PROFILES COMPOSE_ENV_FILES

if (($# != 1)) || [[ ! "$1" =~ ^deploy\ (ghcr\.io/ostapyrih/arclet-network@sha256:[0-9a-f]{64})$ ]]; then
  echo 'Only deployment of an Arclet Network image by SHA-256 digest is accepted.' >&2
  exit 64
fi
candidate=${BASH_REMATCH[1]}
# This file, its parent, the Compose project and .env must be writable only
# by the server administrator, not by the dedicated SSH login.
source /etc/arclet-network/deploy.conf
: "${PROJECT_DIR:?}" "${PROJECT_NAME:?}" "${BACKUP_DIR:?}"
[[ "$PROJECT_DIR" = /* && "$BACKUP_DIR" = /* && "$PROJECT_NAME" =~ ^[a-z0-9][a-z0-9_-]*$ ]]
test -f "$PROJECT_DIR/compose.yaml" && test -f "$PROJECT_DIR/.env"
install -d -m 700 "$BACKUP_DIR"
exec 9>/run/lock/arclet-network-deploy.lock
flock -w 60 9

export ARCLET_NETWORK_IMAGE="$candidate"
files=(-f "$PROJECT_DIR/compose.yaml")
current_files="$PROJECT_DIR/compose.yaml"
if [[ -f "$PROJECT_DIR/compose.override.yaml" ]]; then
  files+=(-f "$PROJECT_DIR/compose.override.yaml")
  current_files+=",$PROJECT_DIR/compose.override.yaml"
fi
image_override=/etc/arclet-network/compose.image.yaml
compose=(docker compose --project-directory "$PROJECT_DIR" --project-name "$PROJECT_NAME"
  --env-file "$PROJECT_DIR/.env" "${files[@]}" -f "$image_override")
api=$("${compose[@]}" ps -q api)
db=$("${compose[@]}" ps -q db)
[[ -n "$api" && -n "$db" ]] || { echo 'No running API and PostgreSQL in the configured Compose project.' >&2; exit 1; }
live_files=$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project.config_files"}}' "$api")
if [[ "$live_files" != "$current_files" && "$live_files" != "$current_files,$image_override" ]]; then
  echo 'The live Compose file list differs; refusing to replace the API.' >&2
  exit 1
fi
previous=$(docker inspect --format '{{.Image}}' "$api")
docker pull "$candidate"
next=$(docker image inspect --format '{{.Id}}' "$candidate")
if [[ "$previous" == "$next" ]]; then
  "${compose[@]}" exec -T api /arclet check
  echo 'The requested image is already running.'
  exit 0
fi
docker tag "$previous" arclet-network:rollback
backup=$(mktemp "$BACKUP_DIR/pre-deploy.XXXXXXXX.dump")
if ! "${compose[@]}" exec -T db pg_dump -U arclet -Fc arclet > "$backup" || ! test -s "$backup"; then
  rm -f "$backup"
  echo 'PostgreSQL backup failed; live API was not touched.' >&2
  exit 1
fi

# Migrations are transactional. Keep the existing API running if one fails.
"${compose[@]}" run --rm --no-deps migrate
if "${compose[@]}" up -d --no-deps --no-build --wait --wait-timeout 120 api &&
   "${compose[@]}" exec -T api /arclet check; then
  printf 'Deployed %s and passed the API readiness check.\n' "$candidate"
else
  echo 'The new API did not become ready; restoring the preceding image. Database schema is not rolled back.' >&2
  export ARCLET_NETWORK_IMAGE=arclet-network:rollback
  if ! "${compose[@]}" up -d --no-deps --no-build --wait --wait-timeout 120 api ||
     ! "${compose[@]}" exec -T api /arclet check; then
    echo 'Rollback also failed its readiness check; operator attention required.' >&2
  fi
  exit 1
fi
