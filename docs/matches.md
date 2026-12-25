# UDP matches and publisher modules

Back up PostgreSQL as described in README, keep the same .env and run
`./deploy.sh` for migration 009. Allow inbound **UDP 8788** on the VPS
and provider firewall. If the HTTPS domain is proxied, set `MATCH_HOST` in
`.env` to a DNS-only hostname or IPv4 address that reaches the UDP listener.
The match ticket includes this host; clients fall back to the HTTPS hostname
when it is omitted. An HTTP-only proxy cannot carry these packets.
Keep HTTPS for login and session requests. Check the API logs for catalog
errors and test a match from a different network. API readiness alone
does not check UDP. A restart ends active games.

## Match servers

Matches run on *nodes*. The main server is node 0. An administrator adds others
at `/admin/servers/`: name, public address, then one `docker run` command on the
new machine. It needs Docker and inbound **UDP 8788**, always this port:
consoles know no other for ordinary Sessions. No SSH key is stored anywhere.

- The command holds a code that works once within 30 minutes. The node swaps it
  at `POST /api/v1/node/join` for a key kept in its `/data` volume; the database
  has digests only. Removing the server revokes the key.
- The node opens one WebSocket to `/api/v1/node/link`. The main server keeps the
  database, sign-in, queues and admissions; the node has the module, account
  numbers and seat keys of its own rooms, and asks for Cloud Data over the link.
  The main server decides whose data a room may reach.
- A new match goes to the connected node with the fewest rooms; one above 80% CPU
  comes last. Before that the main server sends a UDP packet to the node's
  address and waits for word of it over the link, so a closed port shows up on
  the page instead of in a game.
- **Take out of service** stops new matches there. Running ones go on, and Runtime
  instances without players move to another node.
- A link may break for 15 seconds without ending matches. After that the node's
  matches end and its Runtime instances start on another node. A restart of the
  main server ends all matches.
- `nodeProtocol` in `server/node_link.go` changes with the meaning of a frame. A
  node of another protocol gets no matches; the page shows its update command.
  Nodes do not update themselves.

## Session

Using the Sessions actions on the HTTPS API, create or join a room with
`relay` or `wasm` permitted by its signed version policy. For ordinary rooms
the game chooses 1–32 players per creation (`SessionOptions.maxPlayers` in the
SDK); the signed `sessions.max_players` is used by automatic matchmaking and
managed Runtime templates, not as the limit for these rooms. Create, join and
resume issue short-lived UDP credentials. Send an authenticated UDP ping
within 30 seconds. Only the room owner can start it; ordinary gameplay
packets are forwarded once it has started.

UDP keeps the old packet envelope for wire compatibility. Connections are
authenticated using a per-seat key, a sequence number and a message tag.
These packets have integrity and replay protection, not encryption. Keep
private data out of game messages.

Each server runs up to 64 active rooms at once. Sessions can reserve
up to 32 seats, with up to 8 incoming packets per seat per 100 ms. Identity
session validity is checked every five seconds. The retired four-player
lobby actions cannot create or join any room now.

## Publisher workflow

Submit one `.arcb`. The build makes an `.arc` per console and one server
module, which Arclet-Builds keeps in its private `servers/` folder. The module is
never part of an `.arc`: the package only carries the Sessions policy that says
the game has one. Network checks the module when the build finishes and stores
it; when the signed catalog lists the release, the module of the same reviewed
sources is registered for matches. Each version is immutable.
Bump game.json version for any server code change. To verify installation run

    docker compose exec -T db psql -U arclet -c 'SELECT game,version,installed_at FROM match_modules'

A module is compiled once for all rooms that run it; each room has its own
instance, memory and globals. No WASI, imports or start section.
Limits are 1 MiB of code, 1 MiB linear memory, 5 ms per call and a 35 ms
execution budget per second. Linux uses thread CPU time, other builds use elapsed time. The interpreter also has a 100 ms wall-clock watchdog. A trap or timeout ends
the room. See [the SDK server API and online-race example](https://github.com/ostapyrih/Arclet-SDK).

## Disposable local integration

Run `MATCH_BIND=127.0.0.1 ./deploy.sh`. On a disposable database, run the signed catalog, real reconciler and authenticated Store-browser tests from Arclet-Network:

    npm --prefix web ci && npm --prefix web run build
    ARCLET_ISOLATED_CATALOG=1 ARCLET_CATALOG_BROWSER=1 CHROMIUM=/path/to/chromium go test -count=1 -run 'TestSignedCatalog' ./server

These tests generate a local Store root and publisher certificate and start loopback PostgreSQL (initdb and pg_ctl must be on PATH).

Then run `python3 os/tests/online_match.py` and
`python3 os/tests/match_load.py 8` from Arclet. The latter creates
temporary accounts on the local server and measures input to peer delivery
or authoritative snapshot at five inputs per second per room. It reports
aggregate UDP payload bytes per room including both directions and tags.

## Persistent game state

For durable game state, a trusted game server or module reads and writes Cloud Database
under the project's service rules. The server owns simulation and decides when to load
each sector or room; Cloud Database does not launch a server. Sessions are not a save
system. Cloud Database, Cloud Files and player Save Backups are separate services.

## Universal sessions, game storage and Cloud

The local integration harness uses disposable credentials and Postgres.
It is not a second production service. Live Matchmaking and managed Runtime
split Development, Testers and Production by verified launch on one Network
deployment. Ordinary Sessions and Cloud Data have their own contracts.
Live Network needs HTTPS and direct UDP connectivity.

The signed catalog sets sessions per game and release. A game can allow
relay, WASM or both. player_create=false restricts creation to the project
owner. The retired lobby actions are not an alternate admission path. Live rooms reserve 1–32
seats. Reconnect within 30 seconds after the 15 second inactivity timeout.
Explicit leave releases the seat immediately. Sessions have no built-in
persistence. Store durable game state in Cloud Database.

The OS sends authenticated device requests to POST /api/v1/id/lobby.
Session actions are sessionCreate, sessionFind, sessionStart, sessionJoin,
sessionInvite, sessionResume and sessionLeave. Only join, resume and create
issue UDP credentials. arc_accept receives the authenticated account and seat.
Returning -2 from arc_event ends a session normally.

Server code keeps durable state in Cloud Database and Files, from a call, a match and
Runtime alike: see [Authoritative game module](cloud-data-rules.md#authoritative-game-module).
The gameRPC action carries the method in `text`, a retry nonce in `code` and up to 64
bytes of input in hex in `operation`.

Cloud is independent of Store membership and matches. cloudHead returns
next (revision), value (SHA-512) and code (short device fingerprint and UTC
time). `cloudPart` reads up to 4096 bytes from an aligned `cursor` for
revision `job`. `cloudBegin` takes the base revision in `job`, archive size
in `cursor` and SHA-512 in `text`, and returns an upload revision in `next`.
Send each chunk with `cloudPush` using the upload revision as `job`, its byte
offset as `cursor` and hex data as `operation`. `cloudCommit` validates the
archive and its checksum before publishing the revision. A stale revision
yields 409. Profile deletion leaves account data intact.

For local integration use the signed catalog recipe above, adding
`build/toolchain/sdk/sdk/examples/session-lab=build/games/session-lab.arc`.
Build the simulator for each example, then run these in the Arclet checkout.

    python3 os/tests/sessions.py
    python3 os/tests/services.py
    python3 os/tests/cloud_sync.py
    python3 os/tests/online_match.py

These tests register disposable users. Never seed the development key or
test catalog in Production.


### Store/service settings integration

For `tests/service_settings.py`, use the released [CLI](https://github.com/ostapyrih/Arclet-CLI)
and SDK manager in the Python test environment with Playwright. In a sibling
Arclet OS checkout (or set `ARCLET_OS` to it), run `./arclet bootstrap-toolchain`
to install the pinned SDK service-header generator. The test uses CLI's actual
merge and sync implementation, not a second copy in the firmware repository.

## Automatic matchmaking

In Developer Console, select an environment at **Services**, choose the exact
registered Sessions build, and enable its queue.
New queues use the full signed Sessions capacity (`sessions.max_players`) and
use WASM if the signed policy permits it and the module is registered, otherwise
Relay if permitted. Switching off blocks new searches and tells players still
waiting to stop on their next poll. A toggle does not change an existing queue’s
transport or seats or interrupt assigned matches.
Development, Testers and Production use the same hub but never share queue
rows, assignments or metrics. Even identical version numbers do not mix
when the build digests differ. An upload registers the Development and Testers
builds; only a verified device launch can enter the queue. Testers requires an
active signed assignment. No geographic selection, parties or rankings are
added by this service.

Games use the unchanged SDK calls. The trusted launcher supplies the installed
build identity to the internal `POST /api/v1/id/game-services` path. It accepts
`queueJoin`, `queuePoll` and `queueCancel`. Do not send an environment flag from game code.
After `queueJoin`, save `queue.ticket`; send it in `code` when polling or
cancelling. Poll every two seconds while searching. Abandoned searches expire
after 45 seconds; a single search has a ten-minute maximum.

- `waiting`: no room. A temporary allocation failure leaves the ticket queued.
- `assigned`: the same reply also contains the ordinary Sessions admission
  `ticket`, `matchHost` and `lobby.code`. Do not send the queue ticket over UDP.
  There is no manual host start or invite. The server seals the room once the
  full roster connects; if it does not fill within 25 seconds, the attempt ends.
- `cancelled`, `disabled`, `expired`, `ended`: stop polling. A player may
  request a new search. Cancelling an already assigned ticket does not cancel
  the match; use ordinary session leave.
- The launcher renews the short scoped authorization while the game is active.
  Do not ask the client to report authoritative results: use a trusted game
  server/module and write results idempotently by match ID. Relay is not a
  trusted source for rewards or ranking.

Live queue statistics count current waiting, rosters assigned, and average
wait to assignment. A roster assignment does not assert a completed game.

Project owners can read exact-build analytics at
`GET /api/v1/developer/matchmaking/{game}/analytics?environment=<lane>&version=<packed-int>&buildSHA512=<digest>&window=24h|7d`.
Previous version-only counts are not retroactively assigned to a lane.
The historical counts are **searches**, not rosters: `matched` means an
assignment was committed, `cancelled` is an explicit cancellation of a waiting
ticket, and `expired` is the ticket's normal deadline (even if cleanup ran
later). Polls and repeated replies are not observations. Disconnects or loss of
authentication only count if the ticket reaches that deadline; a new session
that replaces the old ticket first does not count the old one. Turning off a
queue excludes in-flight searches that hadn't already timed out, without
cancelling assigned matches.

`buckets` starts with the oldest UTC hour or day and includes the current
partial hour or day. A 24-hour view has 23 completed UTC hours plus this hour;
a 7-day view has six completed dates plus today. `coverage_start` is when this
queue began recording (`null` if it hasn't); ignore zero buckets before that
timestamp, and treat its first bucket as partial. No historical outcomes or
pre-existing tickets are backfilled. Compute the match rate as matched divided
by all terminal searches, or leave it unavailable when there are none.
`p90_wait_ms` is the exact discrete 90th percentile among matched searches,
or `null` if none matched. Only anonymous hourly histograms are retained for
eight days plus the current partial hour; no player, session, ticket, or room
identifiers are stored in analytics.

Games use `arc::Matchmaking` from `<arclet/matchmaking.h>` with
`join`, `refresh` and `cancel`. The console must run firmware with scoped
launch support; installing an SDK alone does not add transport to older firmware.

[Managed Runtime instances](runtime-instances.md) are separate from Sessions and automatic matchmaking.
