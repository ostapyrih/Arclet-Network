# Arclet Network

Phase 7.2 implements the HTTPS readiness contract for Arclet OS and Studio.
The Go service listens behind a reverse proxy. PostgreSQL stays on the Compose
network. Phase 7.3 adds [Arclet ID](docs/identity.md). Phases 7.4 and 7.5 add [Store, Companion and Java ME import](docs/companion.md).

Phase 7.6 adds [friends, presence and private chat](docs/social.md) at /social/.
Phase 8.3 adds [online lobbies](docs/lobby.md) on the same HTTPS service.
Phases 8.4 and 8.5 add [UDP matches and isolated WASM games](docs/matches.md). Compose publishes UDP 8788 on all IPv4 interfaces by default. Set MATCH_BIND=127.0.0.1 for local testing.
The Pixel Yard prototype uses [saved worlds](docs/matches.md#persistent-worlds). Migration 011 adds [per-game usage and developer access](docs/developer.md) at /developer/.

## VPS

Use Docker Engine with Compose v2 and OpenSSL. Run from a stable directory
named Arclet-Network so that Compose reuses the same PostgreSQL volume.

    ./deploy.sh
    curl -fsS http://127.0.0.1:8787/api/v1/status

The script generates .env once, builds and tests the Go server, applies numbered
SQL files under an advisory lock in one transaction, then checks API readiness.
Keep .env private and backed up. Reuse it for upgrades. Add a new SQL file for
every schema change. Modifying an applied file fails its SHA-256 check.
Before upgrading, back up PostgreSQL outside the repository.

    docker compose exec -T db pg_dump -U arclet -Fc arclet > ../arclet-db.dump

After upgrading, verify that / serves the Store, /social/ opens friends, /id/ serves console management and /api/v1/id/ accepts POST requests through the proxy.

Point the DNS A record for arclet.ostapyrih.com at the VPS. Set AAAA only
if IPv6 works. Configure the existing host HTTPS proxy to forward requests
to 127.0.0.1:8787 without caching or rewriting JSON. For Caddy, merge the
site block in docs/Caddyfile into the host configuration and validate before
reloading. Keep the database and API ports private. Check the public endpoint.

    curl -fsS https://arclet.ostapyrih.com/api/v1/status

## GitHub Actions deployment

[Network image](.github/workflows/network-image.yml) builds and publishes the
tested Go/web image for Linux AMD64 and ARM64 to GHCR. Production deployment is
opt-in and uses the exact image digest, not a mutable tag. See the
[server setup runbook](docs/image-deploy.md) before enabling it.

## Protocol v1

GET /healthz returns 204 while the process runs. GET /api/v1/status returns
HTTP 200 and exactly `{"protocol":1,"ready":true}` without a trailing newline
only if PostgreSQL has the enabled protocol row. Otherwise it returns 503.
The fixed body lets an ESP32 compare fragmented responses without a heap
allocation. Keep v1 byte-compatible when adding other endpoints.

Run ./deploy.sh again to upgrade. Use docker compose logs api migrate for
diagnostics and docker compose stop to stop services without deleting data.

## Achievements and profile removal

Deploy migration 007 before updating the firmware. From the home screen the
active console account exchanges one achievement at a time through the sync
endpoint. Progress is monotonic per account, game and achievement. The private
view is under /social/. No score or leaderboard service is involved.

Removing a linked profile requires its console session. The links operation
lists eligible successors for the owner. Detach validates the choice under a
console lock, revokes the slot and drops its Store requests. Changing owners
clears the device queue, including pending Java packages. Accounts and synced
achievements survive unlinking. Run python3 tests/achievements.py against a
disposable local Compose instance to exercise these flows.
