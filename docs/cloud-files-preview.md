# Cloud Files

Cloud Files is for game data such as shared maps or custom levels a game explicitly
implements. It does not collect gameplay recordings and is not Save Backups.
A game's **Database** and **File Storage** collections are different namespaces.
An allowed operation in one does not authorize anything in the other.

## Rules and realms

In Developer Console → Services → Cloud Storage, choose Development, Testers
or Store. Enable game access for that realm (or run `arclet cloud-data
--project ID --env ENV --kind files enable`) and add your collection with
explicit rules. For example, a private text collection:

```json
{
  "version": 1,
  "read": "isOwner",
  "create": "isOwner",
  "update": "isOwner",
  "delete": "isOwner",
  "validate": { "file": { "maxBytes": 65536, "contentTypes": ["text/plain"] } }
}
```

The same JSON can be exported, validated, previewed, or applied through CLI.
```sh
arclet rules preview --kind files --project my-game --env development --collection notes --scope private --file rules.json
arclet rules apply --kind files --project my-game --env development --collection notes --scope private --file rules.json --revision 0
```
For an existing collection, use the revision reported by preview. Shared
collections use explicit rules such as `signedIn` for reads. The initial
player Files path does **not** make games into server actors; do not assume
that the current Database module RPC can write Files.

The service checks byte length, digest and detected media from the received
content before committing. A realm may further limit type and size in rules.
Server storage ceilings are 8 MiB per object and the [volume](game-cloud-data.md) of the
game and the player; objects are not counted. The first firmware profile allows at most 4 KiB per file; the server ceiling is not device capacity.

## Deployment and verification

Migrations 048–050 extend the existing optional schema on the same
Network. Files collections must have rules, and Files opt-in is off initially.
The stock content filter allows opaque data, plain text, and common PNG, JPEG,
GIF, WebP, Wave, MPEG audio and Ogg. Active browser documents are not accepted.
An optional trusted filter executable inside the same container can replace
the stock content policy via `ARCLET_GAME_CLOUD_FILES_INSPECTOR`; it reads
file bytes from stdin and exits successfully only if it accepts the input.
No player-provided path, filename, or arguments are passed to it.
The primary HTTPS ingress must forward the Files route exactly like Database,
including the private transport marker (see the [example Caddyfile](Caddyfile));
without it every Files request answers 403. The API image needs a writable `/tmp`
for staging file bytes.

Games use `arc::Files` from `<arclet/files.h>` (SDK 0.1.7 or newer, Arclet OS
0.1.48 or newer). The signed `files-demo` from the SDK passed create, revision
update and byte-for-byte read-back on a Breadboard Mono with Arclet OS 0.1.48
in Testers. The first firmware profile remains capped at 4 KiB per object. For large asset distribution, use streaming clients and a dedicated asset delivery design rather than assuming this limit supports game-size packages.

## Developer Console file manager

Open **Services → Cloud Storage**, choose Development, Testers or Store,
then choose a collection. **Files** lists keys, detected type, size and
revision. Upload a new key, download a file, edit UTF-8 plain text, or
replace a file with uploaded bytes. Deletion requires selecting the file
and confirming its current revision. **Rules** is separate and uses the
same versioned policy as the CLI.

Only the signed-in project owner can manage files. The console sees shared
files and the owner's own private files, not private files of other players.
Game-client access rules continue to apply to games; console administration
uses its own authenticated owner authorization. Content inspection, file
validation, collection quota and revision checks still apply to console
writes. Turning off game access does not prevent the owner from maintaining
stored files. A file's key is 1–48 letters, digits, underscores or hyphens;
its download extension is derived from detected content.
