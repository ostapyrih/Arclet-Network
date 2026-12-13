# Store and Companion

Deploy migration 003 with the API before installing the new firmware. The proxy
must forward the root path as well as /id/ and /api/v1/. Browse the public Arclet Store at /. Use /id/ to sign in, manage the library and
select a linked console. The browser reads the public GitHub Pages catalog.
Game details accept optional screenshots relative to that catalog. Browser
metadata never supplies a download URL to a console.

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
excluded. Java ME web upload belongs to phase 7.5.

Run tests/companion.py and tests/store_browser.py with Python on a disposable
local Compose instance. Browser tests require Playwright and Chromium.
