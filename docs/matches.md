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
the room. See Arclet sdk/include/arclet/server.h and sdk/examples/online-race.

## Disposable local integration

Run `MATCH_BIND=127.0.0.1 ./deploy.sh`. In Arclet build online-race and
tap-race with sdk/tools/build_game.py and studio/sim_build.py. Generate
a development catalog from the Arclet root with

    python3 sdk/tools/arccatalog.py --key keys/dev.key --out /tmp/site84 sdk/examples/online-race=build/games/online-race.arc sdk/examples/tap-race=build/games/tap-race.arc

From Arclet-Network use the test-only dev key path on a disposable DB.
This registers a development module and must never target production.

    docker run --rm --network arclet-network_default --env-file .env -e ARCLET_TEST_STORE=1 -e PGHOST=db -e PGUSER=arclet -e PGDATABASE=arclet -v "$PWD:/src:ro" -v /tmp/site84:/site:ro -w /src golang:1.25-alpine sh -c 'export PGPASSWORD="$POSTGRES_PASSWORD"; go test -count=1 ./...'

Then run `python3 studio/tests/online_match.py` and
`python3 studio/tests/match_load.py 8` from Arclet. The latter creates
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
`sdk/examples/pixel-yard=build/games/pixel-yard.arc` in the same arccatalog
command. Run the Go integration tests followed by
`python3 studio/tests/worlds.py` from Arclet. This registers 33 local accounts,
fills the world, checks the capacity limit, exercises late joins and confirms
that a Studio command changes the saved board after waking the world.
