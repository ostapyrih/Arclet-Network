# AGENTS.md — Arclet Network

Guidance for coding agents working in this repository: the Go API and React web app
behind Arclet ID, the web Store, the Developer Console, social features, Cloud Data and
matches. `CLAUDE.md` imports this file.

## This repository

| Path | What |
| --- | --- |
| `server/` | Go API (module `github.com/ostapyrih/Arclet-Network`) |
| `web/` | React + TypeScript: Store, consoles, profile, social, Developer Console, homepage |
| `migrations/` | numbered SQL migrations |
| `runtime/wasm/` | isolated WebAssembly game modules |
| `docs/` | identity, companion, social, developer, Sessions and matchmaking (`matches.md`), Runtime instances, Cloud Database, Cloud Files, Cloud Data rules |
| `tests/` | API and browser tests against a disposable local Compose instance |

## Build and test

```sh
go test ./...                              # what the image build runs
(cd web && npm ci && npm run build)        # type-check and bundle
MATCH_BIND=127.0.0.1 ./deploy.sh           # local stack: PostgreSQL, migrations, API on 127.0.0.1:8787
curl -fsS http://127.0.0.1:8787/api/v1/status
```

## Things to know

- **A push to `main` deploys production** (Network image workflow). Test locally or in the
  Development environment first, and push only finished, tested work.
- Add a new numbered migration for every schema change; never edit an applied one (its
  SHA-256 is checked).
- `GET /api/v1/status` returns exactly `{"protocol":1,"ready":true}` with no newline:
  consoles compare these bytes. Keep it byte-identical.
- Consoles talk to Network with small fixed buffers over one persistent TLS connection:
  set `Content-Length` on replies, keep bodies small, and keep error bodies short.
- Cloud Data: Development, Testers and Store/Production never share objects or policies;
  rules are described in `docs/cloud-data-rules.md`.
- Never log request bodies, cookies or authorization data.
- Unknown nicknames in social search answer 401 by design ("Action unavailable" on consoles).

## Arclet at a glance

Arclet is an open handheld game console on the ESP32. Games are small signed modules
(`.arc`) that the OS loads without reflashing. The project is split over several
repositories under `ostapyrih`:

| Repository | What it is |
| --- | --- |
| [Arclet](https://github.com/ostapyrih/Arclet) | Arclet OS firmware, engine, system apps, first-party games, board support, `PLAN.md` |
| [Arclet-SDK](https://github.com/ostapyrih/Arclet-SDK) | public game ABI headers, runtime, asset tools, compiler driver, packager, Jet |
| [Arclet-CLI](https://github.com/ostapyrih/Arclet-CLI) | `arclet`: new, build, sim, upload, services; uses the SDK pinned by each game |
| [Arclet-Studio](https://github.com/ostapyrih/Arclet-Studio) | Studio Core: host simulator, QEMU, USB, profiling |
| [Arclet-Network](https://github.com/ostapyrih/Arclet-Network) | Go API and React web: Arclet ID, Store web, Developer Console, social, Cloud Data, matches |
| [Arclet-Store](https://github.com/ostapyrih/Arclet-Store) | signs and publishes the static catalog; builds Store and Java ME from Arclet `main` |
| [Arclet-Docs](https://github.com/ostapyrih/Arclet-Docs) | developer documentation site, English and Ukrainian |

The plan, the decisions and the checklist live in Arclet's
[`PLAN.md`](https://github.com/ostapyrih/Arclet/blob/main/PLAN.md) (Ukrainian).
When a checklist item is done, mark it there with what was verified, where and on which version.

## Decisions to keep

- **Build, do not preserve.** Arclet is in development. Until 1.0 the game ABI
  (`SystemApi`, `ArcSystemApi`, the `.arc` format), the SDK and the tools change freely:
  rebuild games and apps instead of adding compatibility shims for old builds.
- **System apps are apps.** Settings, Games, Players, Arclet ID, Friends, Chat, Store and
  Java ME are `.arc` modules on the internal System API (`os/system/system_app.h` in
  Arclet). It is not part of the public SDK. The kernel performs system operations; an app
  only shows screens, asks the kernel and shows the result. Each app has permissions and a
  minimum OS in its signed manifest.
- **`arc::ui` is not `arc::game_ui`.** `arc::ui` draws the system screens; one copy lives
  in the firmware and apps call it through `ArcSystemApi::ui` (`os/system/ui_api.h`).
  Games use `arc::game_ui` from the SDK.
- **A profile named by Arclet ID cannot be renamed** in Players.
- **Rendering (PLAN §2.7).** A game describes what to draw; the firmware engine checks it
  and builds the frame's command list; a backend draws it: software on ESP32 and
  ESP32-S3, a GPU backend on boards that have one, a host backend in the simulator.
  A new board or architecture gets a backend in its drivers and games stay the same.
  Resources are registered once and used by handle. Boards report render capabilities.
  Games never read the finished frame: per-pixel work uses the game's own surface,
  effects are requested by name, and the engine answers "what is under this point"
  instead of exposing depth.
- **Flash is the scarce resource.** On 4 MB ESP32 boards the 1.5 MB system slot is about
  94% full. Report the firmware size change of anything that adds code. Prefer modules
  loaded from the catalog for large optional features.
- **One connection to Arclet Network.** The firmware keeps one persistent HTTPS client
  with TLS session resumption (`os/port/esp32/net.cpp`, `api_client.h`). New HTTP code in
  the OS goes through it, and a reply that is not kept is read away before the next request.
- **Languages.** English is the default, Ukrainian the second language. Code, comments,
  commit messages and English docs come first. Ukrainian UI text addresses the player
  informally ("ти").
- **Licences.** The OS, engine, Network and Studio are GPL-3.0-or-later; the SDK and its
  ABI contract are MIT so games can use any licence. The Java ME runtime is our own code:
  do not copy from other JVM implementations.

## Working rules

- **Another agent may be working at the same time.** Run `git fetch` and rebase before
  every push. Never force-push `main`.
- **Pushing to `main` is fine for requested work, but know what it starts:** Arclet-Network
  deploys to production; Arclet-Store republishes the catalog (add `[skip ci]` to
  docs-only commits there); Arclet-Docs deploys the site; Arclet, SDK, CLI and Studio run CI.
- **Releases only on the owner's word**: firmware, SDK, CLI and Studio. Write the release
  notes from what actually changed since the previous release.
- **Secrets.** Never commit or print private keys (`keys/**/*.key`), `.env` files or
  tokens. Never type account passwords into production services; use the browser-code
  sign-in and let the owner approve it.
- **Hardware.** Never erase flash or NVS and never factory-reset the owner's boards:
  `pio run -t upload` is fine, it leaves NVS and the game storage alone. Developer console
  over USB: send `--arclet-dev` and a newline within 700 ms of reset, then single
  characters: `U D L R A B` press a button, `q` is HOME in a game or app, `0`-`9` start a
  library game, `m` memory, `S` screenshot, `v` verify signatures.
- **Ask before** downloading or installing new tools, and before anything that sends
  messages or changes accounts on the owner's behalf.
- **Stop only processes you started.** Work in your own clone, not in the owner's checkout.
- **Report faithfully.** Say what was verified, where (simulator, QEMU, which board) and
  on which version, and what was not.
