# Store and Companion

Deploy migration 003 with the API before installing the new firmware. The proxy
must forward the root path as well as /id/ and /api/v1/. Browse the public Arclet Store at /. Use /id/ to sign in, manage the library and
select a linked console. The browser reads the public GitHub Pages catalog.
Catalog entries may carry an optional base64-encoded 16×16 RGB332
`icon_base64` icon for game tiles; details also accept optional screenshots
relative to that catalog. Browser metadata never supplies a download URL to
a console.

POST JSON under /api/v1/id/ using the existing Arclet ID sessions.

* devices lists linked consoles, their latest firmware, free bytes on the default
  games volume, removable games with packed versions and the last 50 commands
  (active first). Online means a home screen sync within the last 45 seconds.
* enqueue takes console number, game ID and operation (install, update or remove).
  Guests enter pending. Owners enter queued. One active command per game and
  up to 40 active per console. Cancel with cancel before execution starts.
* accept and reject use job ID plus console number on the web. The owner's
  signed-in console profile uses pending for the oldest request and can decide
  with its slot session. Other profiles only see their own requests on the web.
* sync uses a linked console session and reports firmware, free, games and
  optionally job, outcome and detail. The transaction locks the console, applies
  an acknowledgement only to a running job and returns the running job again or
  claims the oldest queued job. No job means an empty object. Repeated polls
  after a lost response return the same task until terminal acknowledgement.

The home screen polls every 15 seconds. The console records its latest result
in NVS. A fresh signed catalog determines compatibility and download size,
including the temporary copy and 8192 bytes of headroom on the actual volume.
The website shows download stage and final result, including need:BYTES for
space errors. The device shows percentage. Removal uses the normal game
deletion path and never calls save deletion. Built-ins and system apps are
excluded. Java ME web imports use the same queue (phase 7.5).

Run tests/companion.py and tests/store_browser.py with Python on a disposable
local Compose instance. Browser tests require Playwright and Chromium.

## Private game imports

Upgrade the API and apply migration 063 before updating consoles. Java ME is
the first supported format. Migration 063 labels queued Java imports without
altering their payloads or approval status. Keep the
proxy upload limit at least 5 MiB. Preserve Content-Length on package
responses, disable caching and avoid recording bodies. The website hosts
the converter and class library under /id/java/ on the API origin.

Under /id/, choose a console and open **Console tools → Import Game**.
The browser identifies Java ME archives and prepared packages by their
contents, not filename. Java ME JARs are converted locally with automatic
dimensions or a fallback such as 128x128. J2P input is sent unchanged. The browser accepts input up to
16 MiB. The service limits the expanded image to 4 MiB, the package to
4 MiB plus 4096 bytes and active imports to eight per console. Available
storage and the target board's image slot may impose lower limits.

* POST /api/v1/id/import?console=N takes application/octet-stream and
  requires the site cookie. The service checks block sizes, DEFLATE, CRC
  and headers, derives the suite ID and queues an owner or guest request.
  The server, not the client, chooses the command's `format` and `runtime`.
* POST /api/v1/id/sync?java=1 advertises support for Java ME imports. The
  pending or claimed import includes `format: "j2p"` and `runtime: "j2me"`.
  Both fields may be absent on a legacy Java request; the payload still
  needs validation. Firmware that does not advertise Java keeps processing
  ordinary Store jobs.
* POST /api/v1/id/package accepts the console's authenticated JSON with
  job ID. Only the target console can stream the running job, including
  retries. The response is binary. The firmware checks the expected ID
  and uses the USB installer's staged verification and atomic rename.
* PostgreSQL clears the private payload with the terminal transition
  (success, failure, cancellation or rejection). Downloads stop at 24 hours.
  The API sweeps expired jobs at startup and once per minute. Metadata
  remains in history. Database backups may contain pending packages,
  so restrict backup access and retention.

Run python3 tests/java_import.py /path/to/test.jar against disposable
local Compose. It uses Chromium, a test MIDlet with automatic and custom
screens, and moves the expiry of its own test job into the past.

### Private artwork

Existing Java ME uploads can still send raw J2P. The Console web importer
can send a multipart J2P upload with a 16 × 16 RGB332 library icon and optional
web cover (JPEG/PNG, at most 512 × 512 pixels and 256 KiB). It reads the icon
of the selected MIDlet locally in the browser or uses an owner's override.
No art downloads or public Store listings are involved. A cover is decoded
and rewritten as JPEG to remove metadata; it never goes to the console.

Only the linked console owner can send or see web artwork. Guests retain the
normal owner-approved raw import flow. The API derives the suite ID from the
validated J2P package, stages the artwork with that exact job and keeps it
only if the owner successfully installs the suite. Pending packages and their
artwork expire together. Installed artwork is retained when the same suite
is updated without new artwork, and removed on owner sync after uninstall
or owner unlink. There is a per-console limit of 64 Java artwork entries.
New firmware opts in to receive the compact icon, which it stores locally
for offline use. Older firmware still imports the unchanged same J2P bytes.

## Games storage on a linked console

Per-install storage is independent of the shared Games setting. Modern firmware
advertises `placement=1` on sync, pending and private package retrieval. An
import or new Store install may carry `storage_target` (`internal` or `sd`).
Requests without a target retain existing behavior. Updates stay on their
installed volume. A target-aware job is not sent to legacy/downgraded clients;
imports include the actual validated upload size as `package_bytes`. The console
still verifies its own free space, catalog/package information and storage
before writing. The website treats free-space reports older than 45 seconds
as unknown, not zero.

After migration 066, the owner's first compatible home sync seeds the shared
Games storage policy from the actual console setting (`internal`, `sd`, or
`ask`). Compatible owner home syncs advertise `gameprefs=1` and may send
`gameStorage:{policy,baseRevision,dirty,ackRevision?}`. A website edit supplies
`storage_target` and the last confirmed `storage_revision` to
`POST /api/v1/id/storage-preference` with `action:"set"`. Only owners may
write. A former owner's cached device sync cannot affect the setting; non-owner
firmware sync ignores this part of the body without invalidating its session. The website shows confirmed and pending values separately and uses the
confirmed policy for installs until firmware acknowledges a pending revision
after saving the setting. Choosing a location for one job doesn't change it.

A stale physical edit does not overwrite the server. It gets `conflict:true`
along with the confirmed policy so it can resolve the conflict explicitly.
A current physical edit that arrives while a web edit is pending supersedes
it visibly; that operation's revision cannot be acknowledged later.
On unlink/owner transfer the old state and pending work are removed. A stale
acknowledgement with no canonical state receives `gameStorageReset:true`; a
subsequent clean sync seeds from the actual physical setting again.

## Closed play sessions

Apply migration 032 and update the API before enabling reports in firmware.
A console's authenticated `sync` with `action: "home"`, and its `social`
actions `play` and `status`, return `playScope`. This is an opaque 32-character
lowercase hex value for the current linked profile, not a credential. It
survives session token renewal. Detaching and re-pairing creates a new scope.
Entering or leaving invisible/offline presence rotates the account's scopes
on **all** consoles; while hidden, the API returns `"off"`. Never collect
while opted out or transfer a journal from one scope to another.

After confirming the current scope, a normal HOME sync may carry one
optional `play` object for a closed game session, including after a reset:

```json
{"game":"metro","version":256,"session":"5f01b22378ee4483a3b3293123bff71a","scope":"2c318470704540c7880281f571606299","minutes":0}
```

Generate a fresh random 128-bit session ID at launch. Version is a packed
24-bit integer; minutes is a count of **completed** minutes (0–65535).
Only HTTP 200 with a `playAck` equal to that session ID confirms persistence.
Retry the same ID after a lost response, not a fresh ID. The server keeps
the largest count per account, installation and session. The original game,
version, scope and UTC day of first successful upload cannot be changed by
retries. A stale scope receives no ACK and does not block normal sync.

The developer overview, its days and games, and project metrics, days and
versions expose only aggregate `play_minutes` and `timed_sessions`. Zero
sessions means no timing data; zero minutes with one session is a valid
short play. No client wall clock, estimated start time or old activity
seconds are used. Launch and active-player metrics are unchanged.

### Unlinking a console from the account page

In **My consoles → ⋯ → Unlink console**, the owner confirms the named console.
If it has other linked players, choose one of them as the new owner first.
Only the owner's account on that console is unlinked; other consoles, other player
sessions, installed games and local/cloud saves stay intact. The management queue
is cleared, just as when detaching the owner on the device. On its next online
identity check or Home sync, the old session is refused and the firmware signs
that profile out. An offline console cannot receive the change until it reconnects.
Linking it again requires an explicit new sign-in or a newly approved code.
