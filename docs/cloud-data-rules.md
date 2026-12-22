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

Games use the SDK's `<arclet/cloud_server.h>`; this section is the contract below it.

A game calls its server module with `arc::Services::rpc("award", nonce, data, size)`.
Declare Database or Files and open it once after the start (a missing object is enough):
that names the running build. The rights behind it are checked again on every call. The
request chooses only a method and input, never a game, environment or account. The
nonce is 8–12 characters, input is at most 64 bytes and the answer 1–128 bytes.

Retry with the same nonce if no reply arrived. Reusing the nonce with
different input or method conflicts. The receipt commits together with the
module's writes and is kept for an hour.

A match or Runtime instance uses the same module and mailbox without a call. Its requests
run outside the match loop, one at a time, each in its own transaction, and a reply is one
more event. It acts for no player, so a private collection needs an `owner`.
The realm and build come from the verified launch of the match. A public session of an
older console is Production; a private one has no access.

The module accepts no imports. In addition to ordinary module exports, it exports

- `arc_cloud_buffer() -> i32`: the mailbox pointer;
- `arc_cloud_size() -> i32`: the mailbox size, 1–128 KiB;
- `arc_cloud_rpc(length: i32, status: i32) -> i32`.

Status 0 delivers a call, 1 asks a match module whether it has a request, and any other
status is the reply to the last request: 200, 400, 403, 404, 409, 413 when the result does
not fit the mailbox, 422, 429, or 503 to try again. A positive return is the length of a
request in the mailbox. A negative one, `-1 - n`, is a call's answer of n bytes. Zero means
nothing to ask; for a call it is a refusal. A refusal, a trap or an invalid request rolls
the whole call back.

All numbers are little endian, names are zero-padded.

| Message | Layout |
| --- | --- |
| call | account i64, method [28], input size u32, input |
| request, 192 bytes and body | operation u8 (1 get, 2 put, 3 delete, 4 list), kind u8 (1 Database, 2 Files), flags u8 (1 has revision, 2 more parts follow, 4 all players), 0, schema i32, owner i64, revision i64, offset u32, size u32, collection [52], key [52], after [52], 4 zero bytes |
| reply, 24 bytes and body | revision i64, schema i32, bytes u32 of the whole object, count u32, flags u32 (1 another page follows) |
| list item | owner i64, revision i64, bytes u32, key [52] |

The body of a `put` or `get` is the JSON document or a part of a file. Without a revision a
write replaces what is there; 0 only creates; a file `get` with one fails if the file was
replaced. `offset` and `size` (at most 48 KiB) pick a part of a file. For a `list`, `size` is
the page, 1–100; it continues after `after`, and with flag 4 after `owner` and `after`.

A call may take 2 seconds and 50 ms of module CPU, with any number of operations, and a
player may make 300 calls a minute in one game. A match has 35 ms of CPU a second for its
events and replies together. A write by the module skips the rules and
field checks, so validate the player's action before writing and never pass raw
operations through from the game.

[Чекліст Arclet і Firestore (українською)](cloud-data-rules-checklist.uk.md).
