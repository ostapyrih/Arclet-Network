"""Retired four-player lobby HTTP contract; disposable Compose only."""
import secrets
from identity import send

user = dict(nick="L"+secrets.token_hex(5), password=secrets.token_hex(12))
device = dict(device=secrets.token_hex(32), slot=0)
auth = device | dict(token=send("register", user | device)["token"])
for action in ("create", "quick", "join", "current", "leave", "ready", "unready", "start", "ticket", "worldCreate", "worldList", "worldJoin"):
    send("lobby", auth | dict(action=action, game="snake", version=256), 410)
print("ok   legacy lobbies and Worlds are retired; Sessions retains the shared path")
