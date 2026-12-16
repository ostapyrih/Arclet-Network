# UDP matches and publisher modules

Back up PostgreSQL as described in README, keep the same .env and run
`./deploy.sh` for migration 009. Allow inbound **UDP 8788** on the VPS
and provider firewall. If the HTTPS domain is proxied, set `MATCH_HOST` in
`.env` to a DNS-only hostname or IPv4 address that reaches the UDP listener.
The match ticket includes this host; clients fall back to the HTTPS hostname
when it is omitted. An HTTP-only proxy cannot carry these packets.
Keep HTTPS for login and lobby requests. Check the API logs for catalog
errors and test a match from a different network. API readiness alone
does not check UDP. A restart ends active games.

## Session

After start, request a lobby ticket with operation `relay` or `wasm`.
The server binds the mode to the game ID and exact version. A missing
WASM module gives HTTP 409. A legacy ticket without operation has no UDP route.
The 32-byte key is hex encoded over HTTPS. Send a ping within 30 seconds.

UDP fields in order are the first eight bytes of SHA-512(key), little-endian
uint32 sequence starting at one per direction, kind, sender, connected seat
mask (one byte each), 0–230 payload bytes, then the first 16 bytes of
HMAC-SHA512(key, all preceding bytes). Kinds 1/2/3 are ping, data and leave.
Server replies set bit 7 and supply the sender and mask. Seat zero hosts.
Sender 255 denotes WASM. The relay excludes the sender. Packets have integrity
and replay protection but no encryption. Keep private data out of game messages.

The service allows 64 concurrent rooms of 2–4 players, up to 8 packets per
seat per 100 ms including ping, 15 seconds of inactivity and 30 minutes per
match. Session and lobby membership are checked every five seconds. Host
departure closes the match. These limits are configuration choices.

## Publisher workflow

Build with the updated Arclet SDK, clang++ and wasm-ld. Publish the signed
catalog and game via the normal Store pipeline. Every five minutes Network
verifies the project or certified Store signature, SHA-512 and package identity,
then loads segment 128 for entries with server=1. Each version is immutable.
Bump game.json version for any server code change. To verify installation run

    docker compose exec -T db psql -U arclet -c 'SELECT game,version,installed_at FROM match_modules'

Each room has a private wazero interpreter. No WASI, imports or start section.
Limits are 64 KiB of code, 256 KiB linear memory, 5 ms per call and a 35 ms
execution budget per second. Linux uses thread CPU time, other builds use elapsed time. The interpreter also has a 100 ms wall-clock watchdog. A trap or timeout ends
the room. See [the SDK server API and online-race example](https://github.com/ostapyrih/Arclet-SDK).

## Disposable local integration

Run `MATCH_BIND=127.0.0.1 ./deploy.sh`. In Arclet build online-race and
tap-race with os/tools/build_game.py and os/tools/sim_build.py. Generate
a development catalog from the Arclet root with

    python3 os/tools/arccatalog.py --key keys/dev.key --out /tmp/site84 build/toolchain/sdk/sdk/examples/online-race=build/games/online-race.arc build/toolchain/sdk/sdk/examples/tap-race=build/games/tap-race.arc

The command above generates an intermediate catalog. Sign its v1 projection
before testing Network (set `ARCLET_STORE` to a checkout of Arclet-Store from
the Arclet root):

    PYTHONPATH="$ARCLET_STORE/tools:os/tools" python3 -c 'import json; from pathlib import Path; import arcrelease, catalog_v1; site=Path("/tmp/site84"); catalog_v1.write(site, json.loads((site/"catalog.json").read_bytes()), Path("keys/dev.key"), b"", arcrelease.sign)'

Network reads only the signed v1 catalog.

From Arclet-Network use the test-only dev key path on a disposable DB.
This registers a development module and must never target production.

    docker run --rm --network arclet-network_default --env-file .env -e ARCLET_TEST_STORE=1 -e PGHOST=db -e PGUSER=arclet -e PGDATABASE=arclet -v "$PWD:/src:ro" -v /tmp/site84:/site:ro -w /src golang:1.25-alpine sh -c 'export PGPASSWORD="$POSTGRES_PASSWORD"; go test -count=1 ./...'

Then run `python3 os/tests/online_match.py` and
`python3 os/tests/match_load.py 8` from Arclet. The latter creates
temporary accounts on the local server and measures input to peer delivery
or authoritative snapshot at five inputs per second per room. It reports
aggregate UDP payload bytes per room including both directions and tags.

## Persistent worlds

Deploy migration 010 using the normal backup and deploy steps. Use one API
instance per database. PostgreSQL holds checkpoints and the API owns live
instances. World instances share the 64-room budget with short matches.
A world has 1–32 seats, accepts late arrivals, and has no host or match timer.
After the last participant leaves and outstanding tickets expire, the server
saves the world and releases its interpreter. It starts again on the next join.

The signed catalog's world object specifies max_players and player_servers.
Registration atomically creates the official world. When enabled each Arclet
ID may create one public world per game version. Every version has separate
worlds and immutable policy. There is no automatic save conversion across
versions. Back up worlds and match_modules together.

POST /api/v1/id/lobby with the usual credentials, game and packed version.
The following actions do not require a match lobby.

- worldList returns capacity, canCreate (omitted when false), and up to eight
  items with id, text, creator nick and online count (zero when absent).
  Pass next as cursor for subsequent pages.
- worldCreate takes text (a title of up to 32 UTF-8 bytes) and returns the
  new ID in next. Network enforces policy and uniqueness.
- worldJoin takes the decimal ID as a code string and returns a UDP ticket
  for a console or Studio. Another ticket for that account in the same world
  replaces its existing connection. Full worlds return HTTP 409.

The UDP ping reply appends a 32-bit little-endian presence mask.
ARC_JOIN provides the authenticated account ID as eight little-endian bytes.
The server module exports arc_world returning a 16 KiB region of linear
memory. The runtime restores that region before join, checkpoints changes
every five seconds, and saves on sleep and graceful shutdown. A crash or
trap may lose uncheckpointed changes. World modules can select one recipient
by setting the high byte of the return value to seat+1. Zero broadcasts.
See Arclet sdk/include/arclet/world_server.h for the typed protocol.

### Local test

Follow the disposable integration instructions above. Build pixel-yard for
the console and Studio alongside online-race and tap-race. Include
`build/toolchain/sdk/sdk/examples/pixel-yard=build/games/pixel-yard.arc` in the same arccatalog
command. Run the Go integration tests followed by
`python3 os/tests/worlds.py` from Arclet. This registers 33 local accounts,
fills the world, checks the capacity limit, exercises late joins and confirms
that a Studio command changes the saved board after waking the world.

## Universal sessions, game storage and Cloud

Apply migrations 017–020 through deploy.sh. Run Development and Production
as independent deployments with separate Postgres databases, credentials,
catalog trust roots and usage series. Development traffic must stay on the
disposable instance. The Studio development endpoint uses loopback HTTP
8787 and UDP 8788. Production needs HTTPS and direct UDP connectivity.

The signed catalog sets sessions per game and release. A game can allow
relay, WASM or both. player_create=false restricts creation to the project
owner. A legacy lobby cannot bypass this policy. Live rooms reserve 1–32
seats. Reconnect within 30 seconds after the 15 second inactivity timeout.
Explicit leave releases the seat immediately. A keyed WASM session has a
single writer for (game, creator, key) across releases. Restore happens
before arc_init. Checkpoint every five seconds and at normal shutdown.
Keep a schema version in persistent state. Migrate old state in arc_init,
or refuse initialization before writing when a schema is unknown.

The OS sends authenticated device requests to POST /api/v1/id/lobby.
Session actions are sessionCreate, sessionFind, sessionStart, sessionJoin,
sessionInvite, sessionResume and sessionLeave. Only join, resume and create
issue UDP credentials. Optional arc_record selects a private rpc record
for arc_accept. Admission receives the authenticated account and seat.
Returning -2 from arc_event ends a session normally.

Game storage actions dataRead, dataWrite, dataDelete and dataList use text
for collection, detail for key, job for expected revision and operation
for hex payload. A zero revision inserts. Nick selects another owner's
public records. Lists return four records per page ordered by revision.
The quota is 512 player records per game with 128 bytes each. A version
byte in the record and a conditional update allow safe schema upgrades.
The protected rpc collection is writable only by the signed WASM module.
gameRPC uses text for method, code for a unique retry nonce and operation
for up to 64 bytes in hex. The isolated arc_rpc handler receives account,
method, input and previous record as specified by sdk/include/arclet/rpc.h.
Its output replaces that record and is returned to the caller. Methods
prefixed shared_ serialize updates to a game-wide record. Validate game
rules in the handler. Retries reuse the result for 24 hours, with at most
4096 receipts per game per account. A changed request cannot reuse a nonce.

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
`build/toolchain/sdk/sdk/examples/session-lab=build/games/session-lab.arc` and Pixel Yard.
Build the simulator for each example, then run these in the Arclet checkout.

    python3 os/tests/sessions.py
    python3 os/tests/services.py
    python3 os/tests/cloud_sync.py
    python3 os/tests/worlds.py
    python3 os/tests/online_match.py

These tests register disposable users. Never seed the development key or
test catalog in Production.


### Store/service settings integration

For `tests/service_settings.py`, use the released [CLI](https://github.com/ostapyrih/Arclet-CLI)
and SDK manager in the Python test environment with Playwright. In a sibling
Arclet OS checkout (or set `ARCLET_OS` to it), run `./arclet bootstrap-toolchain`
to install the pinned SDK service-header generator. The test uses CLI's actual
merge and sync implementation, not a second copy in the firmware repository.
