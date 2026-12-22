# Cloud Data Database

Database is opt-in. The same Arclet Network API and PostgreSQL instance handle
Testers and the Store. **Development**, **Testers** and **Production** are separate realms in
`arclet_game_cloud`, not separate deployments and not client-supplied runtime
modes. This does not read or modify Save Backups, private WASM/RPC state,
legacy Game Records, the isolated Dev candidate, or the one-off canary.
There is no unsigned fallback, public data endpoint or update to the Store
catalog. [Cloud Files](cloud-files-preview.md) is a separate namespace with
its own route and rules.

## Development on the primary (new host + backend)
The standard Arclet Network deployment applies migration 045 to the existing, explicitly provisioned game Database. Fresh opt-in installations use `schema/game_cloud_data.sql`. No additional database or server is needed. The separate development-server candidate is not used. Developer Console → Services → Cloud Database → **Development**: create the intended collection and enable access. The paired account on the console must own the project and the exact installed native package must already be uploaded to its Builds tab.

Standard Arclet OS 0.1.46 or newer classifies a package launched in a one-boot USB development session (`--arclet-dev`) as Development after loader verification, when it is unsigned or dev-signed. The game makes the same SDK calls on all three channels. A verified Store package still selects Production on developer firmware; a signed Testers delivery always uses Testers. An SDK user's manifest cannot select a destination. The host simulator stays offline. No separate developer firmware is needed; installed packages keep their Store and Testers behavior.

## Launch: issued only to the OS

POST `/api/v1/id/cloud-data-launch` on Arclet’s fixed HTTPS service. No query,
cookie, Origin, redirect, compression, or chunked body. Authorization is
`Bearer <existing paired-device Arclet ID session>`, without a new prefix.
The body must be application/json, exact Content-Length, 1024 bytes maximum:

    {"game":"garden","version":66051,"sha512":"<128 lowercase hex digits>",
     "device":"<64 lowercase hex installation identifier>","slot":0,"job":123}

Every field is required. Version is a nonzero packed unsigned 24-bit value.
For an installed Developer Mode package, only the OS adds `"developer":true` with job **0**. This request is not a grant. The API requires the active paired project owner, an enabled Development realm, and the exact immutable uploaded build with inspected Cloud Database capability, both at launch and at every data operation. A missing grant is not retried as Store or Testers.

For a Testers launch send the actual running command ID. The server verifies the
exact device/account/slot, assigned running job, project/build/version, current
dedicated AT28 signature and expiry, and current Testers membership and sharing.
The owner can test without joining their own group, but still needs their own
currently linked device, matching job and signed permit. Reviewer access is
not a player grant. Same-account other-device or queued jobs are insufficient.

For a Store launch send job **0** and the SHA-512 of the local, Store-signed
package. The server reads the pinned official catalog, verifies the signed
index, page and matching game detail, and checks the signed primary or supported
ESP32/ESP32-S3 digest plus publication ID + private build digest/version in SQL.
It does not confuse the bytes of a published package with private upload bytes.
It does not fetch caller-selected URLs, trust current version from the console,
accept unpublished packages, or try Testers when the Store authority is down.
Older frozen public entries without the binding are not new service grants.

The OS checks the actual .arc and never lets a game see the installation key,
account token or launch bearer. The primary authorizes an authenticated paired
profile for a proven eligible build. **This is not remote device attestation.**
A modified host sharing its own credential is not proof of what code it runs;
it still cannot override data owner, project or realm after launch. Do not
store secrets that depend on the trustworthiness of a player host.

Both paths require game SDK 0.2.1 or newer metadata
and the Cloud Database capability (manifest bit 9), projected
from the actual immutable uploaded package, and an active owner-enabled realm.
Success: 200 `{"credential":"cd1.<64 lowercase hex digits>","expiresIn":119}`.
120 seconds is the maximum, shorter for any shorter identity/job/permit expiry.
A new launch rotates the previous lease for that paired slot session. Cache it
only in the OS, use a small expiry margin, never send it across hosts, and clear
it on game exit or account change. On revocation never retry in the other realm.
Do not log/export leases or headers. The backend stores only their SHA-256 digest.
SQL rechecks current paired scope, project access epoch, exact build, eligibility
and publication/Testers rights on every operation; disabling a realm and enabling
it again cannot revive old leases. The Store catalog is validated at launch, not
per keystroke. A catalog-only change takes effect on lease expiry at the latest;
withdraw SQL publication or owner access for immediate denial.

## Player data API

Direct CRUD uses `/api/v1/cloud-data/database/{collection}[/{key}]`. Authorization
is `Bearer cd1.…`; an account token, a Dev delegation token and browser cookies
are rejected. There is no supplied project, realm, user, path, personal account
ID or arbitrary filter. Collections and keys are 1–48 letters (A–Z/a–z), digits,
underscore or hyphen. Collections are private per account by default and can be
shared via [Cloud Data rules](cloud-data-rules.md). Game versions share per-realm
data, never data in another environment.

- PUT `/{key}`: JSON object, maximum 64 KiB on Network (current firmware remains 4 KiB), no Content-Encoding, exact
  Content-Length (not chunked); maximum 32 levels; no duplicate object keys.
  Supply `Arclet-Schema: 1` and `Arclet-Revision: 0` for creation or the exact
  revision for replacement. 204 returns both headers; revisions are opaque
  decimal strings, never JS numbers. A deleted key cannot silently reuse a
  previous revision. Logical byte quota counts normalized stored JSON.
- GET `/{key}`: 200 normalized JSON document with explicit Content-Length
  and schema/revision headers. GET the
  collection for at most 16 metadata records; pass the prior last key as
  `Arclet-After` for continuation. Private collections never give another
  player’s data; shared collections return only rule-permitted objects.
- DELETE `/{key}`: exact schema/revision, no body; 204.
- 400 invalid fields; 401 missing launch bearer; 403 unavailable/unauthorized
  scope or collection; 404 missing document; 409 stale revision; 413 too large;
  415 unsupported content type. 429: `quota_bytes` (the game's volume),
  `quota_owner` (the player's volume), or `busy` (retry only transient busy respecting Retry-After).
  A 503 is unavailable; never bypass authorization or retry against another realm.

## Developer Console · owner control plane

Open the project → Services → Cloud Database. Pick **Development**, **Testers** or
**Store**, create a collection, and enable Database access for that realm. Any
project owner can do this; no operator enrollment is needed. You can inspect
aggregate usage before enabling Store, without touching its data. The CLI
equivalent is `arclet cloud-data --project ID --env ENV enable`.

POST `/api/v1/developer/cloud-data/{game}` with the first-party HTTPS web
Origin and the existing owner web session cookie. Body application/json:
`{"environment":"testers","action":"status"}`. For CLI, use the owner’s Arclet CLI token. Re-applying the current enabled state is a no-op.
Environment is **only**
a control-plane field. Supported environments: development, testers and production.
Actions: status, enable, disable, create (also supplies `"name":"inventory"`).
Maximum 128 collections of each kind per project per realm. Documents are not counted. By
default a game stores 2 GiB in Database and 2 GiB in Files in each realm, and one player
64 MiB and 128 MiB of private data; an object takes its bytes and 256 more. For a large
game the operator sets `volume` or `files_volume` (bytes) in its
`arclet_game_cloud.game_access` row after checking free disk space. Removing/repurposing state is not a Console action. Returns enabled,
collection/schema/quota/status aggregates, never content, keys or tokens.
Runtime/cloud policy is separate from signed builds and the old SDK draft.

## Operator gates and rollback

1. Test on ESP32 and ESP32-S3 with a real signed opted-in game before changing
   a deployment. No implicit migration, no table removal, no default listener
   or enabling of this service. Keep the routes disabled while testing a
   private copy.
2. With the verified primary backup and schema review, apply only
   `schema/game_cloud_data.sql` as one transaction. This is additive in a
   fresh schema and intentionally guarded to database `arclet`; if the
   schema already exists, stop and inspect, never replace existing rows or
   run prior Dev/Canary SQL as a fallback. No grants/collections are created.
3. Set `ARCLET_ENABLE_GAME_CLOUD_DATA=1`, `ARCLET_ENV=production`, and
   `ARCLET_GAME_CLOUD_TEST_PUBLIC_KEY` to the official
   dedicated Testers signer’s public pin (never the private seed). Every
   realm remains disabled until its owner explicitly enables it. The
   obsolete `ARCLET_GAME_CLOUD_PROJECTS` variable is no longer read. Do not
   enable Production for a game while validating Testers.
4. Existing Cloudflare Tunnel → loopback Traefik → API: leave generic routes
   and forwarded-header trust unchanged. The current public HTTP host already
   reaches the ordinary status route; Host and Path alone on that web
   entrypoint do **not** prove HTTPS and must never cause the private marker
   to be injected. Keep this feature off until an exact, independently
   verified edge rule rejects or redirects **all public HTTP methods** before
   forwarding any of the four Cloud Data surfaces (launch, Database prefix,
   Files prefix, owner), or until a separately verified first-party TLS transport to the API
   is available. That production prerequisite has not yet been established
   by the isolated fixture. The production Traefik route (`arclet-cloud-db-trial`)
   carries all four paths. An upstream TLS hop by itself is insufficient if
   the edge also accepted public plaintext.
   With this prerequisite proven, scope the proxy middleware only to those
   four paths on the verified HTTPS ingress and exact public hostname. It
   must overwrite any external X-Arclet-Cloud-Transport request header with
   a private value. Configure ARCLET_GAME_CLOUD_PROXY_IP to the exact actual
   final private socket peer observed at the API container and
   ARCLET_GAME_CLOUD_PROXY_KEY to the same random 32-byte hex secret. Do not
   assume a Docker address, trust X-Forwarded-Proto or share this middleware.
   Preserve the original Host. Keep the API loopback-only/private; never send
   the marker, cookie or bearer to logs or responses. Owner controls remain
   same-origin, and CORS must stay disabled.

5. Rollback: unset the feature flag and restart/reconcile the API, remove
   that dedicated ingress middleware/router or revoke a realm via owner
   settings. API routes are absent with the flag off, and pending leases
   expire without rollover. Leave tables, signed Store files, old data,
   Testers controls and backup endpoints untouched. Verify normal Store
   pages, downloads and Save Backups. No irreversible rollback command.

## Database document manager

In **Developer Console → Services → Cloud Database**, select an environment
and a collection. **Documents** opens individual documents as typed key/value
fields, including nested objects and arrays. **Rules** is separate; its buttons
indicate successful validation or
application in place. The project owner can manage shared documents and their
own private documents; another player's private documents are not exposed.
Project-owner administration still obeys document validation and revision checks;
client access remains governed by the collection's rules.

The primary Network accepts documents up to 64 KiB.
Current device buffers and older isolated Development bridges are unchanged.
