#!/bin/sh
set -eu
cd "$(dirname "$0")"
umask 077
if [ ! -e .env ]; then
  password=$(openssl rand -hex 32)
  (set -C; printf 'POSTGRES_PASSWORD=%s\n' "$password" > .env)
fi
docker compose build migrate
docker compose up -d --no-build --wait --wait-timeout 120
docker compose exec -T api /arclet check
