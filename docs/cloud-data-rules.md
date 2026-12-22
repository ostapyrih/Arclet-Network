# Cloud Data rules v1

The Developer Console and `arclet rules` use the same JSON policy. Rules attach to
one collection in one project and environment. Local Development, Testers and
Store / Production never share objects or policies. A shared collection shares
keys among permitted players in that project and environment. A private collection
keeps one namespace per player. Existing collections without an explicit policy
retain their original private access. Once a policy is set, omitted operations
deny access. Change between private and shared only while the collection has no
documents; this does not implicitly copy or disclose existing data.

Rules guard players only. The game's own server module bypasses them, like the
Firestore Admin SDK, and reaches every player's objects of its game and environment.

An example for a shared scoreboard that players read and only the server module
writes (an omitted operation is denied to players):

```json
{
  "version": 1,
  "read": "signedIn",
  "validate": {
    "fields": {
      "score": { "type": "integer", "required": true, "min": 0, "max": 100 }
    }
  }
}
```

The operation keys are `read`, `create`, `update` and `delete`. Expressions can be
`true`, `false`, `"signedIn"`, `"isOwner"`, or nested objects with
`and`, `or`, `not`. `isOwner` means the current player owns the object; it is
false for shared objects and is not the developer-owner role.
This is not a match-membership predicate:
`signedIn` can read that shared collection from any eligible game launch in its
environment. Do not use it to expose secret state for a private match.

The Database validator can require fields with `required`, accept only listed
fields, and validate types and numeric or string bounds. The common policy
engine also understands validation of server-verified file metadata; this does
not turn on Cloud Files access.

## Manage rules and review changes

Under Services → Cloud Database (or Cloud Storage for files), choose an
environment, open **Rules** on the collection, select the scope, edit the JSON, then validate/apply. The revision
check prevents updates from overturning later changes saved in the web editor
or CLI. For a version-controlled rules file use:

```sh
arclet rules preview --project my-game --env testers --collection scores --scope shared --file scores.rules.json
arclet rules apply --project my-game --env testers --collection scores --scope shared --file scores.rules.json --revision 0
```

Use the revision printed by preview; `0` means the collection is new or has no
explicit rules. CLI commands use the existing developer login and can only
manage a project the signed-in account owns. Apply does not enable Database by
itself; use `arclet cloud-data ... enable` or the Console switch for that.

## Authoritative game module

A game calls its server module with `arc::Services::rpc("cdb_award", nonce, data, size)`
for the method `award`. Declare the Services capability and Database or Files, and
open Database or Files once before the call: the call uses that launch lease. The
request chooses only a method and input, never a game, environment or account. The
nonce is 8–12 characters, input is at most 64 bytes and the answer 128 bytes.

Retry with the same nonce if no reply arrived. Reusing the nonce with
different input or method conflicts. The receipt commits together with the
module's writes and is kept for an hour.

The module accepts no imports. In addition to ordinary module exports, it exports

- `arc_cloud_buffer() -> i32`: the mailbox pointer;
- `arc_cloud_size() -> i32`: the mailbox size, 1–128 KiB;
- `arc_cloud_rpc(length: i32, status: i32) -> i32`.

The first call gets JSON with `method`, `account` and base64 `input`, and status 0. A
positive return is the length of a JSON operation in the mailbox; the next call gets its
result and an HTTP-like status (200, 400, 403, 404, 409, 413 when the result does not
fit the mailbox, 422, 429). A negative return is the length of the final JSON answer;
zero returns null. A trap or an invalid envelope rolls the whole call back.

| Field | Meaning |
| --- | --- |
| `operation` | `get`, `put`, `delete` or `list` |
| `kind` | `database` (default) or `files` |
| `collection`, `key` | the object; `list` has no key |
| `owner` | the player of a private collection, the caller by default |
| `document` | JSON object to `put` in Database |
| `revision` | optional: write only over this revision, `0` only creates; for a file `get`, fail if it was replaced |
| `data`, `more` | base64 part of a file to `put`; the last part has no `more` |
| `offset`, `size` | part of a file to `get`, at most 48 KiB; the result has `data` and the full size in `bytes` |
| `after`, `all` | continue a `list` after this key; `all` lists every player and continues after `owner` and `after` |

`list` returns `items` (owner, key, revision, bytes), 32 a page, and `more`.

A call may take 2 seconds and 50 ms of module CPU, with any number of operations, and a
player may make 300 calls a minute in one game. A write by the module skips the rules and
field checks, so validate the player's action before writing and never pass raw
operations through from the game.

[Чекліст Arclet і Firestore (українською)](cloud-data-rules-checklist.uk.md).
