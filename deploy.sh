#!/bin/sh
set -eu
cd "$(dirname "$0")"
umask 077
if [ ! -e .env ]; then
  password=$(openssl rand -hex 32)
  (set -C; printf 'POSTGRES_PASSWORD=%s\n' "$password" > .env)
fi
# Cloud builders behind a TLS proxy need the same trusted CA for npm and Go.
if [ -n "${REQUESTS_CA_BUNDLE:-}" ]; then
  export COMPOSE_FILE=compose.yaml:compose.ca.yaml
  docker build --secret "id=ca,src=$REQUESTS_CA_BUNDLE" -t arclet-network:local .
else
  docker compose build migrate
fi
docker compose up -d --no-build --wait --wait-timeout 120
docker compose exec -T api /arclet check
