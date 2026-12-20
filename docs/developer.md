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

**Analytics** charts daily confirmed installs and updates from the past 7 or
30 UTC calendar days. Console downloads are grouped by version on compatible
firmware; Companion/web Store downloads do not report the version and have a
separate source view. The weekly active player chart counts unique Arclet IDs
with a reported launch in the 7 days ending on each chart date. The version
breakdown counts each player under their latest launch in that window. Hidden
and offline launches are omitted, and the current UTC day is partial. Average
duration uses completed reports only. A lost connection or reset may leave a
launch without duration. Console reports are client supplied.

**Services** separates UTC monthly usage from current rooms, available session
policies, joinable public sessions, collection sizes and unlocked achievement
counts. Diagnostics show up to 12 recent error categories for a game from a
process-local buffer of 256 events. Restarting clears it. The API omits save
contents, messages, credentials and player identifiers. Set
`STORAGE_WARNING_BYTES` to a positive per-game threshold for a visual warning.
Zero disables this warning. It does not impose a storage limit.

## One-time tests and Development

Apply migrations 021 and 022 before updating console firmware. Rebuild Sessions
packages with the new SDK so the reviewed digest covers their policy.
To share a private build, explicitly send it to the project's test group.
Upgrading preserves membership but does not share existing drafts. Public Store
releases, ordinary owner downloads, and independent Store review permissions
are unchanged.

A group holds up to 32 actual members. Add testers by Arclet ID or use a
reusable link that remains valid until revoked. No seats are reserved by
links, and up to 32 links can be active separately. The upgrade retires
previous single-use links without removing any members. Revoking a link
does not remove people who already joined. Removing a tester blocks them
from rejoining through a link until the owner deliberately adds their Arclet
ID again. Keep invite tokens in URL fragments, and do not capture API
request bodies in logs. The API stores only token digests.

### Managed test signing

Provision a dedicated Ed25519 seed as 64 hex characters in the Network API
secret environment (`ARCLET_TEST_SIGNING_SEED`). Only the corresponding
public key is provisioned in test-capable firmware. Never reuse the Store,
package publisher, developer, or firmware signing secrets. Do not commit the
seed or put it in a firmware environment. Without a configured seed, ordinary
build uploads and Store review still work, but new builds are not eligible for
managed test sharing or console testing.

At the first accepted upload of each immutable build SHA-512, Network signs a
detached permit that binds the project, package digest, UTC signing instant
and deadline 28 × 24 hours later. Re-uploading identical bytes or sharing
again does not issue a new permit. Legacy drafts without a permit and expired
drafts need a newly built upload; shared expired entries remain visible but not
downloadable by testers. Do not expect old firmware to fetch managed tests.
Plan key changes alongside firmware public-key rollout; changing a server
seed does not re-sign existing artifacts.

Authorized testers, owners and eligible reviewers can send a signed private
test artifact up to 2 MiB to a console they own. The job expires in 30 minutes
or at the permit deadline, whichever comes first. Confirm on the console
after comparing the digest prefix. Managed firmware verifies date, scope
and package bytes before running a one-time copy with temporary saves; a
normal public release and independent local developer debug still use their
own trust rules. A managed expiry is not DRM for already copied files or
modified firmware. Native games execute with device privileges and temporary
saves are not a security sandbox.

Run a separate Compose project with its own PostgreSQL volume, credentials,
build repository, origin and ports. Set `ARCLET_ENV=development` only there.
Do not reuse a Production database or publishing token. Development disables
public Store reconciliation and publishing. The owner can activate a private
Sessions build from Builds for network testing against this deployment.
Use a new version for each activation. Production accepts catalog registrations
through the signed Store workflow. Run `python3 tests/services.py` only on a
disposable local instance with Playwright and Chromium installed.

## Projects and reviews

Any Arclet ID can create a private project. **Overview** shows the Store build
and listing separately, with a link to an in-progress or returned build review.
In **Builds**, expand a version to download it, test it privately, submit it
for review, or read reviewer comments. Upload a `.arc` from Builds or
run `./arclet login`, confirm the terminal code in the browser, and then run
`./arclet upload games/my-game` from the SDK. The 30-day CLI token is stored
in macOS Keychain or Linux Secret Service and only permits build uploads to
owned projects. Revoke it with `arclet logout` or in Account settings → CLI access (/id/account/). Existing CLI sign-in links at /developer/cli/ remain valid.
The one-use password flow remains available with `upload --nick DeveloperNick`.
Owners can set the English listing and an optional Ukrainian translation, upload a cover, an
optional square game icon and 2–6 distinct screenshots for review, and invite other Arclet IDs to download private builds. To test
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
INSERT INTO developer_projects(game, owner_id, title, genre)
VALUES ('ardubreakout', :owner_id, 'ArduBreakout', 'arcade'),
       ('arduventure', :owner_id, 'Arduventure', 'rpg');
SQL
```

A conflicting Game ID aborts the insert rather than replacing any owner.
The operation creates only private project records; it does not upload a build
or change the public Store listing.

### Listing-only reviews

An already published game can submit a saved listing from **Store listing → Submit
listing for review**, with no new package or version. The button appears only if
the saved listing differs from the last published release or approved listing.
The review holds the exact languages and media references from that revision;
later edits stay in the draft. A new game must still submit a build for its first
release. Only one review can be open per game at a time.

In **Store listing**, use the pencils to edit the title and description in
each language. Click or drop a file onto the cover or a screenshot to replace
it. Drag the screenshot handles, or focus a screenshot and press Alt + Left
or Alt + Right, to change the order. A pending cover change shows the published
cover separately until the new listing goes live. The × on a draft cover discards
only that replacement. Removing the published cover requires confirmation and
can be undone before review, including after reloading. Cancel or Escape reverts
an individual text field; opening the pencil editor never saves a change.

Choose and save one Store category in the listing before submitting either a
build review or a listing-only review. Category is part of the frozen review
snapshot; a category-only change can be reviewed without a new build. Older
SDKs can still save a draft without sending its category.

The review queue labels these submissions as **Store listing**. Reviewers can
compare the current public listing, inspect the submitted copy, request changes
or approve it. Approval does not publish. **Publish listing** sends only the
approved snapshot to Arclet-Store's listing-only workflow, which starts from
the last successful Pages artifact, rewrites and signs the catalog, and checks
that the installed package filenames, versions, sizes and hashes did not change.
The console marks it published only after the signed catalog names its listing
review ID. A failed deployment can be retried without a new build.

Deploy the updated Arclet-Store workflow before Network migration 029 and the
new cabinet. The normal Store workflow needs a recent successful Pages artifact
to serve as its base; see the Arclet-Store operational note.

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
- Calls and ComputeSeconds combine measured match WASM callbacks (including
  failed callbacks) with successful RPC execution. A retried RPC served from
  its receipt is not a new invocation. Compilation, SQL, and client work
  are excluded. The isolated Development RPC check is not counted.
- Reads and Writes count successful shared-state loads and changed checkpoints.
  Stored is the current byte count of saved regions, even for historical
  reports. Personal Cloud Save and historical GiB-months are future work.

The API checkpoints cumulative series every 10 seconds and at graceful
shutdown. An ambiguous transaction retry replaces the same series. A crash
may lose unflushed data. Service metrics follow the units in
[Unity Gaming Services](https://unity.com/products/gaming-services/pricing).
The implementations and thresholds are independent.

Run python3 tests/usage.py against disposable local Compose only.

### Live sessions and build readiness

The Matchmaking overview shows current Sessions rooms, connected seats,
reserved seats, and public rooms that allow new players. UDP traffic, player
minutes, and CCU are historical multiplayer activity, not matchmaking search
counts or queue duration. The retired four-player lobby API
is not part of Sessions matchmaking.

Runtime shows registration and WASM/RPC export readiness per build. On
Development, an owner can run a smoke check against the exact registered
build. This invokes the fixed `health` RPC method in a fresh sandbox with
empty input and state, checks the reply envelope, and discards it. It does
not query or persist game records, attest a gameplay result, or run in
Production. Recent diagnostics show bounded reason categories since restart;
they contain no game data or raw exception messages.

## Live SDK settings

Migration 024 stores a per-project draft and revision. SDK draft settings
are available before uploading a build. The owner can change a flag with an Arclet
ID browser session or CLI login. Each POST to
`/api/v1/developer/services/{game}` uses JSON. Send `{}` to read or
`{"revision":0,"services":{"runtime":true}}` to patch. Refresh on HTTP 409.
The boolean draft flags are matches, runtime and awards. Legacy cloud hints
are ignored. Matchmaking and Runtime save their own changes independently;
a revision conflict still requires reloading the project draft.
The SDK syncs these flags into game.json and generates arclet_services.h
for the next compilation. A toggle cannot publish a module, change an
installed game or disable cloud sync for players.
Run `python3 tests/service_settings.py` against disposable Compose with a
sibling Arclet checkout to exercise CLI and browser synchronization.

Migrations 025 and 026 extend this endpoint with an SDK manifest and Store
draft. Owner updates compare the revision across both. The SDK can stage
validated PNG/JPEG assets through the existing project asset endpoint with a
CLI token. Only hashes staged for the same project or in its current gallery
may be assigned. The listing and ordered gallery commit with the manifest,
leaving existing submissions and published games unchanged. The optional
`icon` slot holds a square game icon; publishing embeds it in `catalog.json`
as a 16×16 RGB332 `icon_base64` for launcher and web Store tiles. Keep GitHub
private storage configured to transfer images. See sdk/docs/en/api.md in
Arclet for fields and conflict handling.

### Compatibility on new builds

Build with the pinned SDK before uploading. New .arc uploads must contain the
signed package's ACMP compatibility record (minimum Arclet OS version,
automatic floor and SDK payload version). Required and optional features,
buttons and axes come from the module rather than the editable listing.
An empty optional set is valid. Invalid builds are rejected before private
storage, with a reason and instructions to rebuild. Builds already in the
catalog are not rebuilt or changed retroactively. Previously queued older
packages must be rebuilt before approval as a new build release.

New uploads, review submissions and build publishing accept game SDK 0.1.6,
0.1.7 and 0.1.8. ABI remains 0.1. The ordinary OS floor is 0.1.36; Cloud
Database needs 0.1.43, Cloud Files 0.1.48 (SDK 0.1.7 or newer), and
matchmaking or Runtime instances 0.1.50 (SDK 0.1.8). Packages from older SDKs
can still be inspected but must be rebuilt with a supported pin before upload;
existing builds and listing-only reviews remain usable.

The record digest links metadata to exact build bytes, not compiler identity.
The existing account, reviewer and Store signing controls still govern releases.

## Private console serials

Serials are optional. To enable them, provision a dedicated 32-byte random key
as 64 hex characters (for example with `openssl rand -hex 32` in a secure
operator shell). Set `ARCLET_DEVICE_SERIAL_KEY` in the API's secret environment
via your deployment secret store, or in your server-only Compose `.env`
with restrictive permissions. Do not copy it into chat, repo files, CI logs or
build artifacts. Use the same key across API restarts and back it up separately
from the database. Leave it unset to disable enrollment.

For a linked physical ESP32/ESP32-S3 with no serial, an authenticated owner
home-sync response asks firmware for the factory eFuse base MAC on its next
normal home sync. It is not sent by built-in simulators, guests or firmware
against an older API. Only the derived serial is stored; do not capture API
request bodies in proxy or application logs. Only the owner sees the serial,
in the authenticated Consoles API. It is not proof of hardware identity and
cannot pair, claim, link, reset or authenticate a console.

The v1 serial is a domain-separated HMAC-SHA256 truncated to 60 bits and
represented in Crockford Base32 (`ARC-XXXX-XXXX-XXXX`). It is stable for the
same eFuse value and deployment key even after a flash erase and relink.
Multiple installation records can legitimately have the same serial; a rare
60-bit collision is also possible. Serial matches never merge installations.
Rotation, removal, or invalid configuration does not rewrite an existing
serial. A new enrollment after rotation may show a different serial for the
same hardware; keeping the original key is required for continuity across
erases. Any future vendor-provisioned input should use a separate versioned
domain so it cannot change the meaning of v1 serials.

### What Store checks on upload

Browser and CLI uploads run the same server-side package checks. The immutable
build hash identifies the exact bytes that passed validation. A new accepted
build includes a `package_inspection` report with the package format and native
ABI, native segments and their resource modes, a checked WASM export interface,
and any compatible Sessions policy. An export check does not execute the
program or prove gameplay, server availability, or that a feature is usable on
every console. A direct signature without an embedded key has only its
envelope checked at upload; release signing and authorization are separate.

Display modes, required versus optional controls/features, runtime memory
requirements, and network hosts are package declarations. Store checks their
format and structural consistency; it cannot tell from machine code what all
game paths will do. In particular, inspection does not grant network access,
infer required hardware, or use values from the editable Console draft.
Build details and the review queue show **Checked package structure** separately
from **Declared compatibility**. Older builds without a report show only any
recorded compatibility. The report does not change public catalog fields.

### Private multiplayer Canary (Development)

The firmware CI artifact **private-multiplayer-canary** is for private testing,
not a public Store release. In the separate Development stack, upload its
`multiplayer-canary.arc`, share the build with the intended Testers, then use
**Register version in Development** as the owner. Sharing without registration
does not enable the server module. Configure a two-seat WASM queue, and create
an on-demand Runtime template named `pilot` for the same version, with player
access and at least two active instances.

With two linked Development Studio profiles: both press **A** to find a
match, both score with **A**, then check **MATCH COMPLETE**. Press **B** to leave
and **B** again to enter Hangar; press **A** to switch to Outpost. This is the
separate Development Studio workflow. The production Testers device launch
does not forward multiplayer to Development; do not use a public Store
listing as a workaround.

For a reproducible local check, export `ARCLET_PRIVATE_CANARY_PACKAGE` (the
CI .arc path), `ARCLET_PRIVATE_CANARY_SIM` (the native Studio executable built
from the same Canary source), and `ARCLET_INSTANCE_STUDIO_DIR` (Studio source
root). With disposable PostgreSQL tools available, run
`ARCLET_ISOLATED_SERVICES=1 go test -count=1 -run '^TestPrivateServiceFlow$/^private-multiplayer-canary$' -v ./server`.
The fixture uses a temporary database and signing key, never a Store token.

#### Managed device Testers: private multiplayer deployment

A managed firmware build that supports the device gateway keeps general
network access disabled while the test runs. It sends its paired console
session, the running Testers command ID, and the original signed package
digest to the same-origin `/api/v1/id/testers-multiplayer` only. Production
proxies the narrow control actions using a scoped Development credential;
it never forwards the Production device token to Development. UDP
admissions expire after at most 15 seconds without an authorized heartbeat.
The device renews every five seconds once multiplayer has started.

This route is off by default. To enable it, first configure the existing
Testers delegation/mTLS bridge with a dedicated Development database named
`arclet_development`, signed permit public key, and fixed TLS issuer,
audience and current-rights origins. Apply the two optional Development
schemas for scoped credentials and bridge subjects only there. Register
the same complete WASM package there, including its original permit and
digest, enable its bridge project, and configure its queue and Runtime
template. Registration never downloads executable code from a metadata
response. Only owner-authorized or shared current builds can launch.

- Development: `ARCLET_ENABLE_PRIVATE_MULTIPLAYER=1`,
  `ARCLET_ENABLE_SCOPED_DEVELOPMENT_SERVICES=1`,
  `ARCLET_DEV_RUNTIME_AUTHORITY=bridge`, and `MATCH_HOST` must identify
  the dedicated UDP host. Do not mount the Development Cloud Data endpoints
  with this credential audience. The ordinary lobby cannot open a private
  room or attach a public client to its Runtime instance.
- Production: enable the existing Testers issuer and set
  `ARCLET_ENABLE_DEVICE_PRIVATE_MULTIPLAYER=1`,
  `ARCLET_PRIVATE_MATCH_UDP_HOST` and `ARCLET_PRIVATE_MATCH_UDP_PORT`.
  The host must equal Development's `MATCH_HOST`. Pin the HTTPS reverse
  proxy peer using `ARCLET_PRIVATE_MATCH_PROXY_IP` and a dedicated
  `ARCLET_PRIVATE_MATCH_PROXY_KEY`. The HTTPS proxy must overwrite the
  `X-Arclet-Multiplayer-Inlet` header for this exact route; do not accept
  a user-supplied marker or rely on X-Forwarded-Proto. For private service
  DNS names on a shared Docker network, mount the issuing CA bundle as
  `ARCLET_PRIVATE_MATCH_CA_FILE`. A Compose override can
  supply deployment-only settings and TLS files without committing secrets.
- The two deployments can run on one machine with separate databases and
  Compose projects. Set Development `MATCH_PORT` to an unused external
  UDP port, e.g. 18788, while Production keeps 8788. Do not publish Canary
  to obtain the service. Start with an explicit project allowlist and verify
  uninvite, signed deadline and failed transfer, then test on both consoles.
- To exercise the scoped HTTPS/UDP path locally, add
  `ARCLET_RUN_SCOPED_CANARY=1` to the isolated Canary command above. The
  test uses a mock current-rights TLS authority and the real queue, WASM,
  Runtime and Studio clients. The gateway also has a separate TLS test for
  issuer delegation, proof, denial and UDP destination pinning. This does
  not substitute for a physical device or a configured live deployment.

### Services environment selection

The Developer Console sends a logical scope, `production`, `development` or
`testers`, to `POST /api/v1/id/usage` as `environment`. `Usage.Realm` echoes
the selection, while `Usage.Environment` is the actual server deployment.
Neither changes identity, routing, signed build policy or data authority.
Legacy SDK/CLI calls without an explicit scope keep their normal behavior.

Data is returned only where the server can prove its scope:

| Dataset | Store | Development | Testers |
|---|---|---|---|
| Matchmaking queue and per-build history | Published registered versions on the Production server | No separate operational view | Signed distribution build facts on the primary server; the private worker does not provide separate metrics |
| Runtime templates, instances and events | Developer releases and modules registered from the signed Store catalog on the Production server | On the dedicated Development server: owner-only, read-only inventory shared with Testers | Same shared inventory on the dedicated server; the Production console has no authorized cross-deployment view |
| Runtime diagnostics | Production deployment's combined usage, and Store-version live sessions/recent errors | Exact module registration and the existing owner RPC probe on the physical Development server; no split monthly totals | No independent usage totals or event stream |
| Achievements | Latest released declaration/presentation | Project's next-build declarations and private appearance drafts | Exact shared or active assigned Testers build declarations; no presentation or publication control |
| Cloud Database / Storage | Primary control plane's Store data | Primary control plane's Development data; on the isolated Development host only its separate Database controls | Primary control plane's Testers data |

`Services.scope` distinguishes unavailable datasets (`other-deployment` or
`not-separated`) from an available but empty view. Existing player achievement
progress has no recorded environment or build; it is not shown as a scoped
unlock count. On the primary server, `Services.testAchievementBuilds` is an
array, possibly empty; a build's `declarations: null` means no verified receipt
was saved for those exact bytes, not a confirmed zero.

Scoped Matchmaking analytics uses `?environment=production`; scoped Runtime
list and events use `environment` in the request body. They echo the selected
scope and `available`. `Services.scope.runtime: "shared-read-only"` and
`shared: true, readOnly: true` on inventory mean the Development worker
services both Development and Testers; a row's launch channel is unknown.
This doesn't imply separate metrics or permit scope changes. On the Store
view, a signed catalog registration can be visible even when no Developer
release receipt exists. Rows with `manageable: false` do not permit actions.
Scoped queue or Runtime changes still require the Production deployment,
the owner, and an eligible Store build. Achievement drafts and
publication keep their existing owner gates with the optional
`?environment=development` and `?environment=production` respectively.
Cloud owner APIs already require the exact environment in their JSON body.
Separating Development from Testers worker metrics in future requires recording
trusted launch provenance and partitioning queue/runtime and usage records;
existing mixed history cannot be relabeled.

### Private native build upload limit

Normal Developer Console and CLI uploads use the existing private build
repository. GitHub Contents accepts uploaded `.arc` files up to **100 MiB
inclusive**. The project endpoint advertises the same effective capability as
the authenticated upload route; the website reads it rather than hardcoding a
size. The CLI uses the same upload route and reports its size rejection. No
operator switch enables uploads above the current provider's capacity.

A different storage provider supplies its own maximum without UI or API
changes. The application still has an independent, tested **128 MiB** package
parser/heap safety ceiling; raising it requires local verification of package
parsing and memory use. Java ME import, the achievement sidecar, private
on-console tests, final signed Store size and device media checks remain
separate limits.

The retired database-backed preview does not accept uploads and no new binary
payloads are written to PostgreSQL. Previously retained private archives are
identified by their actual storage records, remain owner-readable with their
original SHA-512 verified, and are not deleted by the deployment. Backup and
cleanup of historical binary rows require a separate, verified inventory.

### Approved Store workflow access to archive bytes (disabled)

The separate read-only `GET /api/v1/internal/store-builds/{review}/{game}/{source_sha512}`
is **not** a browser download and is unmounted by default. Building a local
candidate does not unlock large Store approvals or change v1 reconciliation.
Enablement requires the full signed-catalog, publishing, and device path first.

The opt-in `ARCLET_STORE_SOURCE_FETCH=1` requires the immutable GitHub
repository ID in `ARCLET_STORE_SOURCE_REPOSITORY_ID` and an exact trusted
workflow commit SHA in `ARCLET_STORE_SOURCE_WORKFLOW_SHA`. The only accepted
issuer/JWKS are GitHub Actions' fixed URLs; the bearer token must target the
single audience `arclet-store-builds`, identify the protected main ref and
the exact dispatch workflow, and name the first attempt of the recorded run.
GitHub supplies the run's source **Git commit** as the direct workflow SHA,
not a hash of the YAML contents. Store registry-only commits change this
pin, so the fixed-pin candidate is not an unattended deployment setup.
Before enabling, either approve a separate trusted per-dispatch commit
binding or use a reviewed immutable reusable fetch/signing workflow.
Retry a failed run by redispatching through the approved Network path, not by
rereading an old GitHub run with the same ID. Archive data is never served
using a browser cookie, a CLI credential or an arbitrary artifact key.

The database must still have the exact approved review, game, source hash and
assigned workflow run, within 30 minutes of dispatch. The source is rehashed
before any body is sent, and the approval is checked again after that read.
A narrowly eligible pending registration returns HTTP 409 while dispatch records
its run ID; this is not permission to read the bytes. On HTTP 200 the original
source has an exact Content-Length. The publisher separately rechecks that
length and SHA-512 before signing and may only publish final signed bytes if
that resulting package is still at most 128 MiB. Never log workload tokens
or raw issuer responses.

### Signed v2 Store catalog (two independent opt-ins; both off)

`ARCLET_STORE_V2_READ=1` makes the Store web UI a **read-only native catalog
preview**. The browser reads v2 through the same-origin
`/api/v1/store/native-v2/` route: Network verifies the Store-certified detached
signature, current revision, native type and size bounds before returning each
index, page or detail. The preview does not expose an Install or Update action,
even for a console that reports storage placement support. It does not expose
system or driver documents or proxy game payloads. The ordinary v1 workflow
remains the default. A missing, invalid or mixed modern edition is an error,
never a request to open the older catalog.

`ARCLET_STORE_V2_RECONCILE=1` makes Network reconcile reviewer-approved native
releases and listings against v2 instead of v1. The verified signed catalog
must mention the exact project, reviewer-approved build source hash, version
and recorded workflow dispatch; failed or unregistered runs are not marked
published. The final served package digest is separate from the uploaded
source digest. v2 allows up to 128 MiB of **final signed bytes** in the main
package and in each architecture-specific package. The legacy projection
itself remains published and readable by old consumers. Neither flag approves,
dispatches, publishes or installs a large build by itself.

Before enabling an install workflow, use a verified compatibility/capability
for the exact console and signed package variant, check mounted SD and at
least the final signed bytes plus the staging reserve, then check again on
the actual device. A storage-target preference or the old placement capability
does not establish support for large native games.

### Archived native Store publication (disabled by default)

Enable the ordinary signed v2 catalog in Store and deploy its reviewed,
immutable reusable archived workflow first. The Store caller and Network
must both pin the same exact commit of `.github/workflows/publish-archived.yml`.
Network `ARCLET_STORE_SOURCE_REUSABLE_SHA` pins both the reusable workflow
reference and SHA in the GitHub identity; `ARCLET_STORE_SOURCE_WORKFLOW_SHA`
is mutually exclusive and only for the older direct migration mode. The
protected primary caller, original dispatch event, first attempt, immutable
repository ID and exact registered run remain mandatory. A later registry-only
commit does not change the pinned reusable workflow SHA.

Network `ARCLET_STORE_LARGE_PUBLISH=1` unlocks submission/review/dispatch for
archives above 100 MiB only when reusable workload access and signed v2
reconciliation are already configured. Apply the archive review migration
before enablement. The owner submits the exact inspected native package and an
authorized reviewer approves it as usual. Source and expected final byte sizes
are frozen with that review. The Source size is sent to GitHub only as the
separate `archived_source_bytes` input, never from browser fields and never
from arbitrary release metadata. A source with a 72-byte signature gains
128 bytes when Store replaces it with the certified 200-byte trailer; an
already certified 200-byte source does not grow. Both source and final signed
package must fit the 128 MiB cap. The actual downloaded size/hash and final
signing result are checked again by the signer.

The authenticated workload can only read the exact active review and its
committed source hash/size. Signed v2 reconciliation only marks that matching
registered run, source, version and final package size published. Disabling
large publishing does not remove existing private archives. Direct reviewer
downloads, Testers and v2 web console installation remain unavailable for
large archives; signing does not confer any console storage capability.

### Legacy native build migration inventory

The old archive accepted only files **strictly larger than 100 MiB**, while
the current private GitHub Contents provider accepts **at most 100 MiB**.
A valid legacy file cannot be copied to the current provider intact. Keep the
verified owner download and historical review/permit data in place; do not
drop the archive table, trim files or change a SHA to work around the provider.

After the updated Network image is deployed, operators can run the
read-only migration preflight from the Compose deployment:
```sh
docker compose exec -T api /arclet legacy-builds-inventory
# Repeat with the next_cursor from the preceding JSON page, if present:
docker compose exec -T api /arclet legacy-builds-inventory --limit 5 --after '<next_cursor>'
```

The command verifies the exact byte count, ordered parts and SHA-512 using the
same check as private downloads. A valid oversized archive is reported as
`verified_over_provider_limit`, not corruption. Missing, damaged and invalid
historical records are reported separately for investigation. The command
reads only PostgreSQL, never calls GitHub, and changes no storage, ownership,
reviews or releases. It writes no files and prints only internal identifiers,
sizes and status; keep the output private. If interrupted, rerun the previous
page. It is not a linked-table backup, and there is no apply mode on the
current provider. A future provider that can fit the originals will need a
separate verified copy and cutover before any cleanup.
