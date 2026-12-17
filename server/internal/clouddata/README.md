# Cloud Data: isolated backend candidate

This is a **default-off Development Database** candidate, not an available
Production service. Database has an owner-only Console panel and a separate
scoped launch API. File Storage has a test backend only. No public Store
issuer, production object storage, numbered migrations or SDK binding is
included. Do not copy fixture SQL into Production or expose test servers.

## Try it locally

Go 1.25, module dependencies, PostgreSQL's `initdb` and `pg_ctl` on PATH,
non-root POSIX account, loopback available. From the repository root:

    ARCLET_ISOLATED_SERVICES=1 go test -count=1 -race -cover -v ./server/internal/clouddata
    go vet ./server/internal/clouddata

Tests bootstrap a fresh cluster on a random loopback port with a generated
SCRAM password, check its data directory, use synthetic identities, and
stop it on completion. No existing DSN, account, project or service is used.
The fixture deliberately places both environments in one scratch database
to check key isolation even under identical game/version/user values.
Real deployments must use separate databases and object stores.

## Trust boundary

Construct one Store per deployment with a trusted per-request Resolve callback,
**not** a JSON-decoded Scope. Before any wiring, the server must bind OS
provenance to the authenticated device and account. A verified Store launch
resolves to Production; a private launch requires a Development deployment,
the registered SHA-512, valid signed permit and current tester/project access.
Recheck on each operation and again before publishing a streamed file.
Scope must identify a stable, expiring authorization, not a fresh grant on
every callback. A server actor can be supplied only by trusted internal code.
Unknown provenance fails closed, never retrying on the other deployment.

Service capabilities are separate for Database and Files. Neither depends on
multiplayer session membership. These are local contract names, not allocated
SDK flags. Public Game Records are retired, their old rows are not deleted,
and internal WASM RPC and OS Save Backups remain distinct.

## Contract

- Provision collection policy through a trusted control plane.
  A game cannot create collections or widen permissions. Access is owner-only
  by default. Public means readable by other authorized players in this game,
  not anonymous web access. Writes target only the authenticated account.
  Use server-write policies for authoritative state. Public fields belong in
  a different collection from private ones.
- Build version authorizes a request but does not partition its data. Each
  key also includes owner and object name. Each write supplies collection
  schema version plus expected object revision. Revision 0 creates only.
  Existing objects require exact revisions; delete/recreate cannot reuse a
  revision. Stale clients must reread; they may not blindly overwrite.
  Schema is a version marker, not a content validator or automatic conversion.
- Database: Get, Put, Delete, List. JSON objects only, 4 KiB input and JSONB
  output each, 32 levels deep, explicit exponents from -128 to 128. List
  returns up to 16 metadata records; pass the last key as exclusive cursor.
  No SQL strings, DB credentials or arbitrary filter expressions from games.
- File Storage: Upload, Download, Delete, List. Opaque octet streams only;
  1 byte to 1 MiB, SHA-256, 16 KiB blocks. Four in-flight uploads per Store.
  Preflight checks policy, CAS and quota before reading. Unlinked private
  scratch files are quarantined until size, digest and a mandatory trusted
  Inspect callback pass. Tests substitute a synthetic inspector, not a real
  security scanner. Failure discards scratch and preserves the old revision.
  Recheck quota/CAS under the collection lock before atomic replacement.
  The local block table is only a transactional test backend. Download from
  a consistent snapshot; discard all output on error.
- Quotas cover collection bytes, total objects and objects per owner.
  Billing is logical JSONB text bytes or streamed file bytes, not disk space.
  Preflight does not reserve a durable slot: concurrent writers can lose
  the final quota check, but cannot oversubscribe committed state.

## Local HTTP contract

Construct one `NewLocalAPI(db, environment, verifyLaunch, inspect)` per
deployment and reuse it across requests. The environment is fixed at startup.
The implementation has no listener. The integration test uses separate
disposable PostgreSQL clusters and two local loopback servers only.

* `Authorization: Bearer <opaque scoped launch>` is mandatory. The trusted
  VerifyLaunch callback must bind the exact account, paired device, game ID,
  build version and registered SHA-512 to a stable grant and verified service
  permissions. Both channels require a digest. A signed, current private test
  resolves to `test` on `development` only; only a verified Store launch
  resolves to `store` on `production`. Deny on mismatch, expiry, unknown
  channel or server principal. The HTTP API is self-only, even for public
  collections: no owner, project or environment overrides. Cookies confer
  no access. There is deliberately no fallback to another deployment.
* A nil transaction means a fresh authorization check. Inside reads, check
  again against the read-only snapshot, then recheck before sending data.
  Inside writes, recheck after all mutations but before commit, using that
  same transaction and holding locks on the authorization rows through
  commit. No remote verifier call while holding a transaction. The synthetic
  test callback demonstrates these semantics, not an actual issuer.
* Base path `/api/v1/cloud-data/{database|files}/{collection}`; keys and
  collections use 1–48 ASCII letters, digits, underscores or hyphens.
  No query string, URL escaping, content encoding or chunked requests.
  GET collection returns a JSON array of metadata (key, schema, revision
  as a decimal string, bytes and SHA-256 for files). Use `Arclet-After`
  with the last key for the next page. GET `/{key}` returns JSON or a
  downloaded attachment, with `Arclet-Schema`, `Arclet-Revision` and
  for files `Arclet-SHA256`. Files are verified in anonymous scratch
  before any bytes or success headers are sent.
* PUT `/{key}` with an exact Content-Length, `Arclet-Schema` and
  `Arclet-Revision` (canonical nonnegative decimal integers, schema > 0),
  plus `Content-Type: application/json` for documents, or
  `Content-Type: application/octet-stream` and `Arclet-SHA256` (64
  lowercase hex characters) for files. Success: 204 with schema and
  new revision headers. DELETE `/{key}` with current schema and revision,
  no body, returns 204. No client-supplied SQL, paths or ACL changes.
* Errors: JSON error code only. 400 invalid input, 401 missing launch,
  403 denied, 404 missing, 405 unsupported method, 409 conflict, 413 too
  large, 415 unsupported type, 422 quarantine/integrity failure, 429
  capacity or concurrency (see below), 503 internal failure. Clients must discard truncated transfers.
  16 active requests per handler, four uploads maximum, 30-second request
  context and response-controller deadlines when supported.

## Development adapter and storage lifecycle

The opt-in integration fixture uses disposable TLS servers. Startup binds
the game API only on the dedicated bridge with explicit trust configuration.
Use `mountDevelopmentCloudData(ctx, dedicatedDevMux, cfg, inspect)` only on
a dedicated, trusted Development TLS listener, never on a public Store mux.
Both flags default off. Set `ARCLET_ENABLE_DEVELOPMENT_CLOUD_DATA=1` for
Database only (nil inspector allowed). Independently, set
`ARCLET_ENABLE_DEVELOPMENT_CLOUD_FILES=1` for File Storage. A missing
inspector fails Files startup, even if Database is also enabled. A disabled
route is not mounted. Service grants cannot re-enable a disabled path.
Incomplete trust configuration fails enabled startup. Run from repository root with the same dependencies as above,
free loopback port 58478 and no running copy of this test:

    ARCLET_ISOLATED_SERVICES=1 go test -count=1 -race -v -run '^TestPrivateServiceFlow$' ./server

The fixture creates a dedicated `arclet_development` database, applies
`schema/development_service_credentials.sql`, then in one transaction
`server/internal/clouddata/local.sql` followed by
`schema/development_cloud_data.sql`. The latter requires that DB and
credential schema; the entire installation rolls back on the separate
control DB. All Cloud Data tables live inside `arclet_cloud_data`.
This is **not** an automatic migration. Synthetic identities and keys
exercise the real pairing, delegate, exchange and authorization code.

The handler requires development mode, scoped Development services,
an explicit service flag, a dedicated HTTPS origin, the trusted
SQL or bridge authority of that DB, independent AT28 and delegation
verification keys, a content inspector for Files and all tables. The transport must use a short-lived
`dv1.` launch bearer from exchange. Do not send an ID session, console
cookie, device token, owner ID or environment to this API. Every operation
checks the hashed lease, signed delegation and active key, current alias
binding, unexpired paired session, profile slot, live project owner/tester
eligibility, exact activated build and signed AT28, plus the explicit
`dev_access` row for (game, version, SHA-512). Both permission bits
default to false. This gate is **not** automatic binary inspection; a
trusted control plane must provision it, not the game manifest. Registration
requires a session-policy row, not membership of a multiplayer lobby.

For Dev-local pairing, at final mutation the verifier uses the same transaction, locking the
credential, binding, session, profile link, project, tester (if non-owner),
build, registration, session policy and capability rows FOR SHARE. A
membership change or scanner failure cannot promote unapproved bytes.
The fixture policy decodes small PNGs; it is not a production scanner.

A new game version or new pairing does not create a new inventory. Losing
access ends operations, not data retention. Disabling a build grant also
preserves the data. A successful conditional replacement/deletion retires
the old blocks atomically. Deleting the Dev account cascades to its own
objects and blocks. Removing a collection is restricted while objects
remain. No backup or legacy game record is copied, updated or read by the
Cloud Data path. Logical bytes do not represent physical disk billing.
Temporary files are unlinked immediately and closed after the operation.
Stopping the tests disposes of the cluster; no daemon is left serving data.

## Production-linked private Testers (Development data only)

The combined test also exercises a separate control deployment, an internal
read-only mTLS origin and the Development TLS receiver. The approved bridge
project must be enrolled. A running Testers command, paired Arclet ID,
valid signed AT28 and ECDSA P-256 holder proof authorize exchange, never
a Store catalog match. `Prepare` projects approved registration metadata
and an unrelated service actor at exchange. It does **not** create a Cloud
Data permission. The per-build `dev_access` grant and collection policy
must independently allow the operation. Tests provision them explicitly.
The bridge tables from `schema/development_bridge_subjects.sql` are required.

For each fresh operation and after inspecting uploads, the adapter checks
authority via the dedicated mTLS client, outside any database transaction.
Reads are rechecked before sending results. A failure, timeout, disabled
project, invalid scope, cancellation or loss of Testers membership denies
the request. Re-inviting a tester does not revive a cancelled command.
No remote credential, account, backup or game data is copied to Dev.
Runtime uses the bridge's read-only Current, not its Prepare.

The final local transaction rechecks and locks the scoped credential,
local alias mapping, enabled project, registration, build, session policy
and Cloud Data capabilities; it pins the same signed delegation fingerprint.
There is **no distributed atomicity**: a source-side change after the last
successful mTLS check may race an in-flight local commit. The next fresh
request must revalidate. These tests run only against disposable databases
and ephemeral keys; they do not prove a real deployment or hardware client.
A verified Production Store-launch resolver is a different trust path and
is not included here.

## Development Console · project owner

Services → Cloud Data → Database is separate from OS save backups and
from internal session and RPC state. The app reads the deployment
label from the existing usage API. Production never sends a control
request. File Storage displays Unavailable; no upload or grant UI exists.

The owner needs an **independent local Development web account**, an
existing project owned by that account and a previously approved bridge
project. Do not import Production credentials or issue an anonymous owner.
Use the normal HTTPS Dev web origin. The dedicated game TLS listener does
not accept cookies. In addition to its configured trust keys, certificates
and opt-in schema, the bridge requires ARCLET_ENV=development,
ARCLET_DEV_RUNTIME_AUTHORITY=bridge,
ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES=1 and
ARCLET_ENABLE_DEVELOPMENT_CLOUD_DATA=1. Keep Files off.

1. Launch a signed private build with a relay policy via Testers. On
   successful exchange the bridge projects the exact registration, but
   does not grant Database access.
2. As owner, create a private collection such as inventory and enable
   that build. Access is for its exact version and SHA-512 only. The
   newest 16 live relay registrations are inspected; only signed eligible
   builds appear. Disabling access keeps data for future authorized builds.
3. Exercise the game transport, then refresh the Console to see aggregate
   usage. It never shows player IDs, keys, values, secrets or file data.
   All enabled versions of the project use the same collections. A player's
   records are private to that player's per-game identity.

POST /api/v1/id/cloud-data-console requires same-origin HTTPS Origin,
application/json and a valid non-device owner session cookie. No query,
Authorization, ACL, environment, SQL or player selector. Supported payloads:

    {"game":"garden","action":"status"}
    {"game":"garden","action":"create","name":"inventory"}
    {"game":"garden","action":"enable","version":66052,"sha512":"<128 lowercase hex digits>"}
    {"game":"garden","action":"disable","version":66052,"sha512":"<128 lowercase hex digits>"}

Every success returns game, environment (development), collectionLimit,
collections (name, schema, ownerLimit, itemLimit, byteLimit, items, bytes)
and builds (version, sha512, enabled). Up to 8 owner-private collections;
each has schema 1, 64 KiB, 64 documents and at most 8 documents per player.
No policy widening, arbitrary quota choice, deletion or player impersonation.
409 means duplicate collection or stale build transition; refresh before
acting. 429 quota_collections means use an existing collection. Access
denial or service outage must never cause a Production retry.

### Game transport reference · no current SDK shortcut

One create request on the pinned Development origin, no trailing newline
in the body. The OS/transport supplies the short-lived scoped credential;
never paste it into the browser or store it in project files.

    PUT /api/v1/cloud-data/database/inventory/slot1
    Authorization: Bearer <scoped launch>
    Content-Type: application/json
    Content-Length: 9
    Arclet-Schema: 1
    Arclet-Revision: 0

    {"qty":5}

On 204 read Arclet-Revision as a decimal string. A GET of the same key
returns the object and current headers. To update, use that revision,
not zero. A write with the old revision returns 409. Logical bytes count
the normalized JSONB representation, not the raw request length.

Run the optional browser test from the repository root after installing
Playwright Python and Chromium. It passes a synthetic owner cookie via
stdin only, uses the actual SQL-backed services and a loopback TLS origin
and blocks outbound requests. No Production identity or session is used.

    (cd web && npm ci && npm run build)
    ARCLET_ISOLATED_SERVICES=1 ARCLET_ISOLATED_CLOUD_BROWSER=1 CHROMIUM=/usr/bin/chromium go test -count=1 -race -v -run '^TestPrivateServiceFlow$' ./server
    CHROMIUM=/usr/bin/chromium python3 tests/services_browser.py

For player API errors show distinct remedies, not a generic retry:

* 409 `conflict`: reread object and collection schema before editing.
* 413 `too_large`: reduce bytes (JSON ≤4096, file ≤1048576).
* 422 `quarantined`: verify file integrity and content policy.
* 429 `quota_bytes`, `quota_items`, `quota_owner`: show the matching
  meter and correct limit. Do not automatically delete objects or retry.
* 429 `busy`: temporary concurrency cap; respect Retry-After.
* 401/403: require a fresh authorized launch, never try another deployment.

## Before deployment

No verified Store issuer or Production adapter is included. Do not use the
standalone test callback or ordinary account tokens on either deployment.
Add audited policy editing, schema validation, cross-collection
quotas, TLS, listener limits, idempotency receipts and per-principal rate limits. Supply private object storage, explicit content
policy/scanning, reservations and resumable chunks with expiry/cleanup; never
issue persistent credentials or unauthenticated URLs. Reconcile interrupted
promotions. Test all of this through OS, Studio and SDK against independent
deployments before exposing any endpoint or advertising support.
