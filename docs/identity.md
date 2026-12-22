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
  finish may name another slot of the same device than start did.
- First successful console binding wins ownership. Each slot stays bound to
  one account even after sign-out. Local names and saves never leave the
  device. Resetting NVS generates a new device identity. A factory reset first
  calls reset with device alone, which removes the console, its sessions and its
  player links; accounts stay. If that call was missed, the old record merges
  into the new one by serial (see developer.md). Transfer, PINs,
  remote package management and cloud saves are separate features.

A sign-in that the player links of a console refuse answers 409 with a code:
"account" when this slot is linked to another account, or "slot:N" when the
account is linked to slot N. The console offers that player or a new one and
repeats the request. A 409 without a code from register is a taken nickname.

Responses use 200 for success, 400 for malformed JSON, 401 for invalid
credentials or code, 409 for conflicting links or nickname, 429 for a busy
service, 503 for database failure. Requests are limited
per session, sign-in attempts per nickname (20 a minute) and new accounts in total
(120 a minute). Client addresses are not used: set proxy rate limits for them.

## Account settings

The signed-in web settings use the existing `__Host-arclet` cookie only.
All three operations are `POST /api/v1/id/{operation}` with JSON and `Cache-Control: no-store`.
They neither accept a console credential nor take a target username/account ID.

- `account-settings`: `{}` reads `{nick, display_name, email}`. `nick` is
  immutable. Unset private fields are returned as empty strings.
- `account-profile`: `{display_name, email}` replaces both private fields.
  Send an empty value to clear it. A display name is optional, at most
  64 Unicode code points and 256 UTF-8 bytes after trim; no control characters,
  bidi formatting controls or line separators. Contact email is optional,
  unverified, and limited to 254 bytes; no messages are sent. It is not
  usable for login or recovery. Neither field is published to Community,
  console clients, or the usual identity `me` endpoint.
- `account-password`: `{current_password, new_password}` changes a
  password after verifying the current one. The new password must be
  10–63 UTF-8 bytes; use characters available on the console keyboard if
  you sign in directly on a console. Existing passwords of up to 128
  bytes are accepted as the current password. Success returns `{}` and a
  new session cookie; all old browser sessions are signed out. The
  operation leaves console sessions, approved pairings, CLI connections,
  console ownership, and the recovery code unchanged. It does not send email.

The UI can distinguish `invalid`, `invalid_name`, `invalid_email` and
`invalid_password_length` (400), `denied` (401), `forbidden` or
`incorrect_password` (403), `busy` (429) and `unavailable` (503).
Never log request bodies, passwords, contact fields or session cookies.

## Checks

Use a disposable local Compose database. The tests create random accounts.
Run `python3 tests/identity.py` and `python3 tests/account_settings.py`.
With Playwright and Chromium installed, also run `python3 tests/browser.py`.
These tests connect to loopback only. `API_PORT` selects a different local port.
Run `go test ./...` for unit checks.
