# Developer Console

Run the normal backup and upgrade steps for migrations 010 and 011. Forward
/developer/ and its subpaths to the API. Use one API instance per database.
The Store, console management and developer pages share Arclet ID sign-in.

The operator verifies the publisher's identity and game ID against the Store
before granting read-only metrics access. Example commands from the Compose
directory are

    ./developer-access.sh grant pixel-yard DeveloperNick
    ./developer-access.sh revoke pixel-yard DeveloperNick

A game title, client device or author string cannot establish ownership.
Access is scoped to an account and exact game ID, across all versions.
Opening /developer/ lists those games. /developer/games/pixel-yard/ shows
one report. Grants include historical aggregates. Revocation takes effect on
the next request. Use separate deployments for development and production.

## Monthly usage

POST /api/v1/id/usage with the browser session cookie. Optional JSON fields
are game (exact ID) and code (YYYY-MM in UTC). Empty results omit usage.
Reports expose aggregate counters without player identifiers, tokens, saves,
chat messages or packet contents. These are operational estimates. No pricing
or payment rules are applied. Measurement starts with this deployment.

- Minutes counts connected seat time from the first authenticated UDP ping
  until drop, timeout, replacement or room termination. Parallel connections
  count separately. AvgCCU divides total seat time by elapsed UTC month time,
  including idle time. Peak is the maximum simultaneous count for that game.
- Ingress counts authenticated, accepted UDP datagrams in bytes. Egress counts
  successful outgoing UDP writes per recipient. Both include the match header,
  tag and heartbeat traffic. IP, UDP headers and HTTPS are excluded.
- Calls and ComputeSeconds cover WASM arc_event invocations and execution
  time, including failed calls. Compilation, SQL and client work are excluded.
- Reads and Writes count successful shared-state loads and changed checkpoints.
  Stored is the current byte count of saved regions, even for historical
  reports. Personal Cloud Save and historical GiB-months are future work.

The API checkpoints cumulative series every 10 seconds and at graceful
shutdown. An ambiguous transaction retry replaces the same series. A crash
may lose unflushed data. Service metrics follow the units in
[Unity Gaming Services](https://unity.com/products/gaming-services/pricing).
The implementations and thresholds are independent.

Run python3 tests/usage.py against disposable local Compose only.
