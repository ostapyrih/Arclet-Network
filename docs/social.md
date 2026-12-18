# Friends and chat

Deploy migrations 005 and 006 with the API before the matching OS. Forward
/social/ to the API service along with the existing routes. No new port is
needed. The site uses the Arclet ID cookie. Consoles send their installation
key, slot and session token. Both POST JSON to /api/v1/id/social.

## Scope of a profile

Use the exact nickname (case-insensitive) to look up a profile. Only the
nickname and avatar are shared outside a friendship. A relation describes
the requesting user's own request, friendship or block. Friends can read
the contact list (accepted friendships only), status and recent games.
A block severs the connection and prevents new requests and chat. Unblocking
does not restore the friendship. A second player's session cannot read the
first player's messages. Reports are stored in social_reports for operator
review. No automatic penalty is applied.

The browser crops an image locally to a 12×12 thumbnail in a 16-color
palette. Only those pixels are uploaded. An avatar can also be one of six
built-in designs. The firmware maps the thumbnail to its display palette.

## Actions

* profile, contacts, activity take an optional nick. Empty means the current
  account. Use next as cursor for the following page of four entries.
* request, accept, cancel, reject, remove, block and unblock take nick.
  report also takes the reason in text.
* avatar takes a digit 0–5 or 144 hexadecimal palette indices in text.
  status takes online, away, dnd, invisible or offline. Invisible and
  offline both appear offline to other people and suppress new activity.
* play accepts the game ID from the console at launch. Offline games turn
  the radio off. Playing expires on the next active home sync or after
  15 minutes. Other online presence expires after 90 seconds of inactivity.
* send and invite take a friend's nick and text (message or game ID).
  A room code is accepted only when Sessions issues the invite; the retired
  [lobby codes](lobby.md) are rejected.
  Text and reasons allow up to 144 UTF-8 bytes. Sending messages, invitations,
  reports and requests shares a limit of 45 per account per minute.
* history returns newest first. read marks incoming messages through the
  supplied cursor. Replies include unread counts when nonzero. History
  remains in PostgreSQL after removal, but requires friendship to access.
  Transport is HTTPS. Messages are not end-to-end encrypted.

The browser polls the active conversation every six seconds and contacts
every ten. The launcher shows unread counts for the active slot on home sync.
Open or refresh a conversation to fetch new messages. The console keyboard
cycles from Latin through symbols to Ukrainian. The six emoji shortcuts
use text labels on the console and Unicode on the wire.

Run tests/social.py and tests/social_browser.py with Python on a disposable
local Compose instance. Browser tests require Playwright and Chromium.
