# Cloud Files (unreleased integration)

Cloud Files is for game data such as shared maps or custom levels a game explicitly
implements. It does not collect gameplay recordings and is not Save Backups.
A game's **Database** and **File Storage** collections are different namespaces.
An allowed operation in one does not authorize anything in the other.

## Rules and realms

In Developer Console → Cloud Data → File Storage, choose Development, Testers
or Store. Enable File Storage for that realm and add your collection with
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
Server storage ceilings are 1 MiB per object, 4 MiB per collection, 64 objects
per collection and eight collections per realm. The first firmware profile allows at most 4 KiB per file; the server ceiling is not device capacity.

## Deployment and verification

Migrations 048 and 049 extend the existing optional schema on the same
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

Do not mark this integration released until the SDK packager, Store
verification, OS, Console/CLI and docs agree on the new capability and the
same signed demo has passed write/read verification on a real device.
