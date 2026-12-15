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

## Private Java ME imports

Upgrade the API and apply migration 004 before updating consoles. Keep the
proxy upload limit at least 5 MiB. Preserve Content-Length on package
responses, disable caching and avoid recording bodies. The website hosts
the converter and class library under /id/java/ on the API origin.

Under /id/, choose a console and a JAR or a prepared J2P. The browser
converts JARs locally with automatic dimensions or a fallback such as
128x128. J2P input is sent unchanged. The browser accepts input up to
16 MiB. The service limits the expanded image to 4 MiB, the package to
4 MiB plus 4096 bytes and active imports to eight per console. Available
storage and the target board's image slot may impose lower limits.

* POST /api/v1/id/import?console=N takes application/octet-stream and
  requires the site cookie. The service checks block sizes, DEFLATE, CRC
  and headers, derives the suite ID and queues an owner or guest request.
* POST /api/v1/id/sync?java=1 advertises support for import commands.
  Older firmware keeps processing ordinary Store jobs.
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
