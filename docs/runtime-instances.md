# Runtime Instances

A Runtime instance is a server process for a developer-chosen string key, not
a map, persistence system, or matchmaking queue. No Cloud Database files
or documents are created or moved by the instance service. Your game owns
durable state and its schema. Sessions still handles matches, and the automatic
matchmaker remains a separate service.

## In the Developer Console

Under **Services → Runtime → Servers**, register a template using a verified
WASM Sessions build. A template pins the build version, seat count, active
instance limit, client access, launch mode and idle policy. Edits are allowed
only while the template has no running instantiations; stop those servers before
changing their build or capacity. The signed build sets the upper seat limit.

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

The first release runs on one worker per deployment. Development and Production
use separate Network deployments and database scopes. This is not a regional
scheduler: a key such as `eu-1` is never interpreted as a hosting selection.
The worker uses a single database ownership lock and retries failed/stopped
processes that are still desired running. This does not claim distributed HA.

## Game API

Games use `<arclet/runtime_instances.h>` from SDK 0.1.8 (Arclet OS 0.1.50 or newer). Call one operation at a
time and poll. The SDK keeps transport credentials out of the game:

```cpp
arc::RuntimeInstances runtime;
runtime.join("overworld", "-128:-128");
// Poll until 200. While still connected to the first instance:
runtime.prepare("overworld", "-127:-128");
// Poll until ready; ask the game server for permission, then:
runtime.transfer("overworld", "-127:-128");
```

Preparation does not reserve a seat. A match can fill before the client joins.
The equivalent authenticated POST operations on `/api/v1/id/lobby` are
`instancePrepare`, `instanceJoin`, and `instanceTransfer`. All take the current
registered `game` and packed `version`, `text` (template) and `detail` (key:
1–64 UTF-8 bytes, no control characters). Transfer additionally takes `code`
(the current incarnation's room code). The caller must be actively connected to
that source, as the same Arclet ID device session. Versions are not mixed.
A successful prepare returns `instance.id` and no UDP credentials. A successful
join/transfer adds a limited-lived seat admission and the existing UDP host.
403 means denied, 409 a stopped/full/incompatible target, 429 a quota, and 503
a worker/boot failure or retry. Retry transient errors with a delay.
The firmware/Studio transfer path only replaces the old socket after the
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
  Use the existing Cloud Data rules and server RPC when the game needs storage;
  there is no implicit Cloud Database access from a tick callback.

## Owner CLI

With CLI 0.1.9 or newer, sign in against the exact target Network origin, then:

```sh
arclet runtime --project my-game list
arclet runtime --project my-game configure overworld --version 1.0.0 --seats 16 --on-demand --allow-players
arclet runtime --project my-game start overworld -- '-128:-128'
arclet runtime --project my-game events 42
arclet runtime --project my-game stop 42
arclet runtime --project my-game restart 42
```

The owner endpoint `POST /api/v1/developer/runtime/{game}` accepts the same
operations and is scoped to the project's authenticated owner. Retiring a
stopped or sleeping registration frees the key quota, not any game data.
Devices need Arclet OS 0.1.51 or newer for instance routing; Studio Core 0.1.4
runs the same calls without a console.
