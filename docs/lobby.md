# Online rooms (8.3)

Deploy migration 008 and the API before the console update. The existing
HTTPS proxy handles POST /api/v1/id/lobby. Gameplay also requires [UDP 8788](matches.md).
Use the normal Arclet ID browser cookie or console device, slot and token.
Open Online lobby in Arclet ID or use the lobby panel at /social/.

## Room lifecycle

- Send action create for a private room or quick to find the oldest public
  room with space, creating one if needed. Supply game (installed game ID)
  and version (major × 65536 + minor × 256 + patch). Web requests use
  inventory from a linked console. The launcher reads its local manifest.
- Each room has a random eight-character hexadecimal code. Join with action
  join, code, game and version. Codes can be forwarded. The server checks
  compatibility, room state, capacity and mutual blocks. A player has one
  seat across all their devices. Concurrent searches reserve up to four.
- Send action invite to /api/v1/id/social with the friend's nick, game ID
  in text and current room code in code. The sender must be a member.
  History returns the game ID in game and the code in text. Older game-only
  invitations have empty text and remain readable.
- Action current reads or resumes the account's room. No lobby property
  means there is no active membership. The response includes lobby and
  items with one-based seats, nicknames and readiness. Members renew their
  seat when polling. The web panel polls every 6 seconds while visible and
  the console every 12 seconds while in the room. A disconnected player has
  90 seconds to resume. Host expiry closes the room.
- Use ready or unready with code, game and version. Only the host can start
  with code after at least two members are ready and nobody is waiting.
  A started room waits up to five minutes for a match ticket. Leave with action leave
  and code. Host departure or leaving a started room closes it for everyone.
  Conflicts return HTTP 409. Refresh with current after a lost response.
- A console can request action ticket with code, game and version after
  start. The random 256-bit ticket expires after 30 seconds. Only its digest
  is stored, bound to the seat and session. Reissuing replaces the previous
  ticket. The launcher keeps account credentials and the ticket out of the
  game. See [matches](matches.md) for the operation field and ticket handshake.

Run python3 tests/lobby.py and python3 tests/social_browser.py only on a
disposable local Compose stack. The timeout test changes one generated
room's expiry using the project's database container.
