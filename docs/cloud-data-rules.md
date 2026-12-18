# Cloud Data rules v1

The Developer Console and `arclet rules` use the same JSON policy. Rules attach to
one collection in one project and environment. Local Development, Testers and
Store / Production never share objects or policies. A shared collection shares
keys among permitted players in that project and environment. A private collection
keeps one namespace per player. Existing collections without an explicit policy
retain their original private access. Once a policy is set, omitted operations
deny access. Change between private and shared only while the collection has no
documents; this does not implicitly copy or disclose existing data.

An example for a shared scoreboard maintained by the server module:

```json
{
  "version": 1,
  "read": "signedIn",
  "create": "isServer",
  "update": "isServer",
  "delete": "isServer",
  "validate": {
    "fields": {
      "score": { "type": "integer", "required": true, "min": 0, "max": 100 }
    }
  }
}
```

The operation keys are `read`, `create`, `update` and `delete`. Expressions can be
`true`, `false`, `"signedIn"`, `"isOwner"`, `"isServer"`, or nested objects with
`and`, `or`, `not`. `isOwner` means the current player owns the object; it is
false for shared objects and is not the developer-owner role. Ordinary native
requests never satisfy `isServer`. This is not a match-membership predicate:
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

The separate server-side module RPC uses an existing verified Cloud Database
launch lease. It fetches the module embedded in the exact inspected upload; the
network request can choose a gameplay method and input, not a game, environment,
account, Database key or elevated role. Direct reads and writes from the
existing firmware and game SDK still use the existing Database commands.

From existing 0.1.46 firmware and SDK 0.1.6, perform any normal Database GET
first (404 is enough to open a launch lease), then use
`arc::Services::rpc("cdb_award", nonce, data, size)` for the module method
`award`. Declare both the Database and Services capabilities. Use the existing
8–12 character RPC nonce and limits of 64 input/128 output bytes. If the lease
has expired, open Database again before retrying. Other Services RPC methods
are not affected. The `cdb_` prefix opts into the scoped module path.

Retry with the same nonce if no reply arrived. Reusing the nonce with
different input or method conflicts.
The receipt and successful Database operations commit together.

The sandbox still accepts no imports. In addition to ordinary module exports,
export `arc_cloud_buffer() -> i32` (8 KiB mailbox pointer) and
`arc_cloud_rpc(inputLength: i32, status: i32) -> i32`. The first call gets JSON
with method/account/input and status 0. A positive return gives the length of
a JSON request in the mailbox: operation `get`, `put` or `delete`; collection,
key, and for writes schema, revision and optionally document. The next call
receives status and result metadata/document. A negative return gives the
length of the final JSON response (maximum 128 bytes); zero returns null. A trap,
invalid operation envelope or exhaustion of the operation budget aborts the
transaction. The host checks both collection rules and payload validation.
Players must not be allowed to pass raw Database operations through gameplay
methods. Validate game actions before requesting elevated writes.

[Чекліст Arclet і Firestore (українською)](cloud-data-rules-checklist.uk.md).
