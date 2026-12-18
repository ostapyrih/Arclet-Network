# Old four-player lobbies (retired)

The pre-Sessions lobby actions `create`, `quick`, `join`, `current`, `leave`,
`ready`, `unready`, `start`, and `ticket` are no longer available. A compatible
authenticated request to one of these actions on `/api/v1/id/lobby` receives
HTTP 410. Use the Sessions APIs for new games: create a session, discover
public sessions, join privately by code or invitation, and start or resume it.

The historically named `/api/v1/id/lobby` path and `lobby` response field
are still the wire envelope for Sessions, Worlds and other operations.
No migration deletes historical database rows or messages.
