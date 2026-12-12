# Arclet ID, phase 7.3

The console and https://arclet.ostapyrih.com/id/ use same-origin JSON POST
requests at /api/v1/id/{operation}. The reverse proxy must preserve the request
body and Set-Cookie. Never log request bodies, authorization data or cookies.

- register accepts nick, password and optional email. A nickname has 3–20
  ASCII letters, digits or underscores and is unique without regard to case.
  Use 10–63 characters available on the console keyboard for direct login.
  Email is optional metadata. It is not verified or used to recover accounts.
- login accepts nick and password. recover accepts nick, recovery and the
  new password. Registration and recovery return a one-time display of the
  32-digit hexadecimal recovery secret. Recovery revokes all active sessions
  and outstanding approvals and replaces the recovery secret atomically.
- Web sessions last 30 days. Browser tokens never appear in JSON. Console
  requests include device (a random 256-bit installation secret encoded as
  lowercase hex) and slot (0–3). Console sessions last 90 days. Send the
  token with the same device and slot to me or logout. A new login rotates
  only that slot's token. Passwords are salted with PBKDF2-HMAC-SHA256 at
  600,000 iterations. Recovery codes, tokens and device keys are stored as
  digests. NVS on a development console is not encrypted by this software.
- For browser pairing, start returns a short code and a private ticket to
  the console. The user signs in or registers on the website, then submits
  code via approve. Only poll with the original device, slot and ticket can
  retrieve the approved nick. Confirm the nickname on the console with
  finish using the same fields plus nick. A successful finish consumes the
  request. It expires after five minutes. Starting again invalidates it.
- First successful console binding wins ownership. Each slot stays bound to
  one account even after sign-out. Local names and saves never leave the
  device. Resetting NVS generates a new device identity. Transfer, PINs,
  remote package management and cloud saves are separate features.

Responses use 200 for success, 400 for malformed JSON, 401 for invalid
credentials or code, 409 for conflicting links or nickname, 429 for a busy
service, 503 for database failure. The single-instance request budget is
shared. Set proxy rate limits before opening public registration.

## Checks

Use a disposable local Compose database. The tests create random accounts.
Run python3 tests/identity.py and optionally python3 tests/browser.py with
Playwright and Chromium installed. Both connect to loopback only. API_PORT
selects a different local port. Run go test ./... for unit checks.
