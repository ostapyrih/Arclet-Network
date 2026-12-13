# Developer Console

Run the normal backup and migration steps before upgrading. Forward
`/developer/`, its subpaths and `/api/v1/developer/` to the API. Use one API
instance per database.
The Store, console management and developer pages share Arclet ID sign-in.

The operator verifies the publisher's identity and game ID against the Store
before granting read-only metrics access. Example commands from the Compose
directory are

    ./developer-access.sh grant pixel-yard DeveloperNick
    ./developer-access.sh revoke pixel-yard DeveloperNick

A game title, client device or author string cannot establish ownership.
Access is scoped to an account and exact game ID, across all versions.
Grants include historical aggregates. Revocation takes effect on the next
request. Project owners also see analytics for their own projects.

**Analytics** shows confirmed web Store installs and updates in the last 30 UTC
calendar days, counted from the rollout of Store analytics. Active players are
unique Arclet IDs with a reported launch in the last 7 or 30 UTC calendar days,
including today. Direct console installs and offline or hidden launches are
outside this report. The service usage API and collection remain available
for future service-specific dashboards.

## Projects and reviews

Any Arclet ID can create a private project. Upload a `.arc` from its page or
run `./arclet login`, confirm the terminal code in the browser, and then run
`./arclet upload games/my-game` from the SDK. The 30-day CLI token is stored
in macOS Keychain or Linux Secret Service and only permits build uploads to
owned projects. Revoke it with `./arclet logout` or at `/developer/cli/`.
The one-use password flow remains available with `upload --nick DeveloperNick`.
Owners can set the English listing and an optional Ukrainian translation, upload a cover and
2–6 distinct screenshots for review, and invite other Arclet IDs to download private builds. To test
the downloaded build with clean, offline Studio flash, run
`./arclet run my-game.arc --test-build`.

`Submit for review` submits the selected package and a snapshot of the listing. A reviewer
can download the same package and request changes or publish it. A release must
use a higher version than the current Store listing; legacy imports preserve
their existing Game IDs, credits and licenses. Verify the Arclet ID before
granting operator-managed reviewer access:

    ./developer-access.sh reviewer-grant DeveloperNick
    ./developer-access.sh reviewer-revoke DeveloperNick

Reviewer and Usage grants do not assign a Store game to an account. For the
one-time onboarding of ArduBreakout and Arduventure, the operator can create
projects under the verified Arclet ID from the Compose directory. Set `nick`
to the intended account and retain only the rows being onboarded:

```sh
docker compose exec -T db psql -U arclet -X -v ON_ERROR_STOP=1 -v nick=Thulaak <<'SQL'
SELECT id AS owner_id FROM accounts WHERE nick=:'nick' \gset
INSERT INTO developer_projects(game, owner_id, title)
VALUES ('ardubreakout', :owner_id, 'ArduBreakout'),
       ('arduventure', :owner_id, 'Arduventure');
SQL
```

A conflicting Game ID aborts the insert rather than replacing any owner.
The operation creates only private project records; it does not upload a build
or change the public Store listing.

### GitHub configuration

- Set `DEVELOPER_BUILD_REPO` in the Network Compose environment to the private
  build repository `OWNER/REPO` with an initialized default branch. Set
  `DEVELOPER_BUILD_TOKEN` to a credential with Contents read/write for that
  repository.
- In Arclet Store Actions, set `ARCLET_BUILD_REPO` to that same private
  repository and set `ARCLET_BUILD_READ_KEY` to a dedicated private SSH key
  whose public key is a read-only deploy key in the build repository. The
  existing Store signing secrets stay in Actions.
- Set `DEVELOPER_STORE_TOKEN` in the Network Compose environment to a credential
  with Actions read/write for `ostapyrih/Arclet-Store`. The publishing workflow
  uses its own `GITHUB_TOKEN` to persist approved release records on `main`.

GitHub stores the package bytes (up to its 100 MiB regular-file limit); Arclet
Network serves them only after authorization and stores the project, hash and
review state in PostgreSQL.
The cabinet marks the release published when it sees the review ID and original
build hash in the signed Store catalog. WASM registration follows the existing
Store synchronization path. Studio private testing is offline; a separate
Development deployment is needed for private network testing.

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
