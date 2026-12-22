# Runtime Instances

A Runtime instance is a server process for a developer-chosen string key, not
a map, persistence system, or matchmaking queue. No Cloud Database files
or documents are created or moved by the instance service. Your game owns
durable state and its schema. Sessions still handles matches, and the automatic
matchmaker remains a separate service.

## In the Developer Console

Under **Services → Runtime → Servers**, register a template using a verified
WASM Sessions build. A template pins the exact registered build (including its digest), seat count, active
instance limit, client access, launch mode and idle policy. Edits are allowed
only while the template has no running instantiations; stop those servers before
changing their capacity. A new build has its own template. The signed build sets the upper seat limit.

- **Owner only** is the default. **Allow signed-in players** grants regular
  admission to the template, subject to the server's admission policy. Use
  the WASM `arc_accept` hook for game-specific restrictions.
- **Start missing instances on request** allows a game to create missing
  keys (otherwise the owner must start them). A public template with this flag
  may be started by authorized players. Use this flag only for keys and
  quotas the project is willing to expose; deployments have hard bounds on
  capacity and persistent keys.
- **Keep running with no players** keeps the game tick alive. Otherwise an
  empty process sleeps after the configured delay and starts on the next
  authorized request. Its instance ID survives. Owner **Stop** disables even
  on-demand restarts for the stopped key until the owner starts it again.
- **Restart** and **Stop** disconnect players. A new generation gets new
  admission credentials; the stable instance ID and key do not change.
  Events are bounded lifecycle history, not raw game logs. CPU is the module
  budget used in the current measurement window, not host CPU percentage.
  The player UI has no administrative rights.

Development, Testers and Production are logical lanes on the same worker.
The launcher proves the device/profile and installed build automatically. A Testers
launch additionally needs the active signed assignment; a Development launch
requires owner authorization. A game never chooses a lane or passes a realm
token. The same template, key and version in different lanes (or two digests of
one version) address different instances. The Console lists only the selected
lane. Historical version-only records are not relabeled. Usage records the
actual loaded build, and the per-lane view combines only servers within that lane.
This is not a regional
scheduler: a key such as `eu-1` is never interpreted as a hosting selection.
The worker uses a single database ownership lock and retries failed/stopped
processes that are still desired running. This does not claim distributed HA.

## Game API

Games use the unchanged `<arclet/runtime_instances.h>` API. Call one operation at a
time and poll. The SDK keeps transport credentials out of the game. The
console must run firmware with scoped launch support:

```cpp
arc::RuntimeInstances runtime;
runtime.join("overworld", "-128:-128");
// Poll until 200. While still connected to the first instance:
runtime.prepare("overworld", "-127:-128");
// Poll until ready; ask the game server for permission, then:
runtime.transfer("overworld", "-127:-128");
```

Preparation does not reserve a seat. A match can fill before the client joins.
The launcher's internal POST operations on `/api/v1/id/game-services` are
`instancePrepare`, `instanceJoin`, and `instanceTransfer`. The launcher supplies
the exact build identity. The game supplies only the template name and key
(1–64 UTF-8 bytes, no control characters). Transfers are bound to the current
source admission and the same Arclet ID device profile; lanes and builds never mix.
A successful prepare returns `instance.id` and no UDP credentials. A successful
join/transfer adds a limited-lived seat admission and the existing UDP host.
403 means denied, 409 a stopped/full/incompatible target, 429 a quota, and 503
a worker/boot failure or retry. Retry transient errors with a delay.
The firmware transfer path only replaces the old socket after the
destination acknowledges the new admission over UDP. The game decides what
transition means and when to write state; the service does not copy memory,
store inventory, or automatically roll back gameplay mutations.

WASM servers use `<arclet/runtime_server.h>`:
- `ARC_INSTANCE_KEY(length)`: optional. Pass the opaque UTF-8 key through
  `packet` before `arc_init`; return 1 to accept. Do not treat it as a file path.
- `ARC_INSTANCE_TRANSFER_ALLOWED(account,length)`: required for a transfer out
  of that instance. `packet` contains destination template, a single NUL,
  then the key. Return 1 to allow that exact destination. Keep the hook
  side-effect-free: a client might retry after a transient failure.
- Existing `ARC_SESSION_ACCEPT` may refuse admission at the destination.
  The host runs WASM without adding network or filesystem imports for instances.
- The module reads and writes Cloud Database and Files itself through its
  [mailbox](cloud-data-rules.md#authoritative-game-module). Start loading the world in
  `arc_init` and save it once more on ARC_FINISH: the worker finishes requests of a
  stopping instance for up to 3 seconds and does not start it again before that.

## Owner automation

Use **Services → Runtime → Servers** for the selected environment in Developer
Console. The authenticated owner endpoint `POST /api/v1/developer/runtime/{game}`
takes an explicit `environment`. Configure and start use the exact
`buildSHA512`, and stop/restart/events/retire are resolved only inside the
selected environment. Retiring a stopped or sleeping registration frees the
instance key, not any game data.

Raw Studio host compilation is not a verified Development build launch. It
does not gain access to a live Arclet Runtime instance merely by using the
same source version.

## Studio Development profiler

On the canonical service router, Studio uses
`POST /api/v1/developer/runtime/{game}/profile` with an Arclet CLI bearer
token. Every request checks token expiry, project ownership, the uploaded
version and SHA-512 digest, and the matching WASM entry in the Development
lane. The route has no environment selector. The Store and Testers lanes and
the legacy version-only worker never contribute samples.

Send JSON fields `action`, `version` (packed integer), `buildSHA512`.
Use `start` once. For `read`, `pause`, `resume` and `stop`, include the
returned `capture` and set `after` to the last received `cursor`. Read
periodically. The in-memory ring holds 4096 measurements per build for
five minutes and returns an explicit `lost` count. One capture can run per
build and up to 16 builds per API process. A process restart clears them.

The worker measures WASM event wall time, thread CPU where available,
linear memory, connected seats, UDP bytes and packet queue time. Instance
and generation identify the source. Times are relative to capture start.
A value of -1 indicates unavailable telemetry. Runtime traffic is counted
between samples. No game packets, access tokens or account identifiers
enter the capture.

An owner can issue `probe` with a method name during recording. It runs a
fresh VM from the exact selected module with a synthetic caller, empty input
and empty state. The API returns execution measurements and output length.
It discards the reply and sees no Database or Files. Probe instance 0 is
separate from live server events. This action grants no additional RPC rights
to game clients.
