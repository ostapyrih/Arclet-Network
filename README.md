# Arclet Network

[Website](https://arclet.ostapyrih.com/) · [Web Store](https://arclet.ostapyrih.com/store/) · [My consoles](https://arclet.ostapyrih.com/id/) · [Developer Console](https://arclet.ostapyrih.com/developer/) · [Arclet OS](https://github.com/ostapyrih/Arclet) · [Developer docs](https://ostapyrih.github.io/Arclet-Docs/) · [Catalog publisher](https://github.com/ostapyrih/Arclet-Store)

Arclet Network is the **Go API and React web app** for Arclet ESP32 handhelds.
Players can pair a console, queue a game from the browser and play online.
Developers can share private builds, submit games for review and track installs
and active players.

Network keeps accounts, device queues and game state in PostgreSQL. The
[Arclet Store repository](https://github.com/ostapyrih/Arclet-Store) signs and
publishes the static catalog and game packages. To change the storefront UI,
start in [web/](web/). To change how packages are published, use Arclet Store.

## Find your starting point

| Task | Guide |
| --- | --- |
| Sign in, recover an account or pair a handheld | [Arclet ID](docs/identity.md) |
| Queue installs, manage the game library or import Java ME games | [Store and Companion](docs/companion.md) |
| Manage friendships, presence and private chat | [Social features](docs/social.md) |
| Upload a build, review a listing without changing the binary or read analytics | [Developer Console](docs/developer.md) |
| Connect players and run game logic | [Sessions, automatic matchmaking and WebAssembly modules](docs/matches.md), [Runtime instances](docs/runtime-instances.md) |
| Store game data in the cloud | [Cloud Database](docs/game-cloud-data.md), [Cloud Files](docs/cloud-files-preview.md), [access rules](docs/cloud-data-rules.md) |

## Run locally

Install Docker Engine with Compose v2, OpenSSL and curl. From a fresh checkout:

```sh
git clone https://github.com/ostapyrih/Arclet-Network.git
cd Arclet-Network
MATCH_BIND=127.0.0.1 ./deploy.sh
curl -fsS http://127.0.0.1:8787/api/v1/status
```

Look for `{"protocol":1,"ready":true}`, then open [the local homepage](http://127.0.0.1:8787/)
or [the local Store](http://127.0.0.1:8787/store/).
The [deployment script](deploy.sh) creates `.env` only if absent, builds the
web app, runs the Go tests, starts PostgreSQL, applies migrations and checks
API readiness. The [Compose stack](compose.yaml) defaults to production mode.
For repeated local runs, put `MATCH_BIND=127.0.0.1` in `.env`: otherwise UDP
8788 binds to **all IPv4 interfaces** by default. Keep `.env` private, back it
up and reuse it across upgrades.

Use `docker compose logs api migrate` for diagnostics and `docker compose stop`
to stop services without deleting data. Publishing reviewed games requires
[additional repository access](docs/developer.md).

## Operate a deployment

Keep the same Compose project name and working directory across upgrades so
Compose reuses the PostgreSQL volume. **Back up the database outside the
repository before upgrading:**

```sh
docker compose exec -T db pg_dump -U arclet -Fc arclet > ../arclet-db.dump
```

Add a new numbered [SQL migration](migrations/) for each schema change. Pending
migrations run under an advisory lock in one transaction. Editing an applied
file fails its SHA-256 check.

- **Build on the host:** run `./deploy.sh` again from the same directory.
- **Deploy a prebuilt image:** [Network image](.github/workflows/network-image.yml)
  builds and publishes the tested Linux AMD64 and ARM64 image to GHCR.
  Production deployment is opt-in and uses an exact digest, not a mutable tag.
  Follow the [server setup runbook](docs/image-deploy.md) before enabling it.
- Player files, the Store copy, backups and host names:
  [data on the server](docs/server-data.md).

Point your DNS A record at the host and add AAAA only if IPv6 works. Adapt the
[example Caddy site](docs/Caddyfile) to your domain and validate before reloading.
Forward HTTPS to `127.0.0.1:8787` without caching or rewriting JSON. Preserve
request bodies and cookies, but never log them or authorization data. Keep
the database and API ports private. For public matches, expose UDP 8788
separately and configure [MATCH_HOST](docs/matches.md) if needed.

Verify that `/` serves the homepage, `/store/` the Store, `/id/` manages consoles, `/profile/` opens the account profile and `/social/` opens
friends, `/developer/` loads and the proxy forwards POST requests under
`/api/v1/id/`. Check readiness on your domain, for example:

```sh
curl -fsS https://arclet.ostapyrih.com/api/v1/status
```

## Protocol v1

`GET /healthz` returns 204 while the process runs. `GET /api/v1/status` returns
HTTP 200 and exactly `{"protocol":1,"ready":true}` without a trailing newline
only if PostgreSQL has the enabled protocol row. Otherwise it returns 503.
The fixed body lets an ESP32 compare fragmented responses without a heap
allocation. Keep v1 byte-compatible when adding other endpoints.

## Achievements and profile removal

Deploy migration 007 before updating the firmware. From the home screen the
active console account exchanges one achievement at a time through the sync
endpoint. Progress is monotonic per account, game and achievement. No score
or leaderboard service is involved.

Removing a linked profile requires its console session. The links operation
lists eligible successors for the owner. Detach validates the choice under a
console lock, revokes the slot and drops its Store requests. Changing owners
clears the device queue, including pending Java packages. Accounts and synced
achievements survive unlinking. Run `python3 tests/achievements.py` against a
disposable local Compose instance to exercise these flows.

## License

[GNU General Public License v3.0](LICENSE).
