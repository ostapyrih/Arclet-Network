"""Companion state machine on an isolated local database."""
import secrets
from identity import send

def account(device, slot):
    login = dict(nick="A"+secrets.token_hex(6), password=secrets.token_hex(12))
    cookie = send("register", login)["cookie"]
    session = dict(device=device, slot=slot)
    token = send("login", login | session)["token"]
    return cookie, session | dict(token=token)

device = secrets.token_hex(32)
owner, console = account(device, 0)
guest, second = account(device, 1)
stranger, unrelated = account(secrets.token_hex(32), 0)

def view(cookie=owner):
    return send("devices", {}, cookie=cookie)["devices"][0]

number = view()["number"]
assert view()["owner"] and not view(guest)["owner"]
request = dict(console=number, game="snake", operation="install")
send("enqueue", request, 401, stranger)
send("enqueue", request, cookie=guest)
send("enqueue", request, 409, owner)
job = view()["queue"][0]
assert job["state"] == "pending"
cmd = dict(console=number, job=job["id"])
send("accept", cmd, 401, guest)
send("pending", second, 401)
assert send("pending", console)["command"] == job
send("reject", console | cmd)
assert view(guest)["queue"][0]["state"] == "rejected"
send("enqueue", request, cookie=guest)
cmd["job"] = view()["queue"][0]["id"]
send("accept", cmd, cookie=owner)
sync = console | dict(firmware="0.1.12", free=42, games={})
task = send("sync", sync)["command"]
assert task["id"] == cmd["job"] and task["state"] == "running"
assert send("sync", sync)["command"] == task
send("cancel", cmd, 401, owner)
ack = sync | cmd | dict(outcome="failed", detail="need:1024")
assert not send("sync", ack)["command"]
send("sync", ack | dict(outcome="done"))
assert view()["queue"][0]["detail"] == "need:1024"
send("enqueue", request, cookie=owner)
cmd["job"] = view()["queue"][0]["id"]
send("cancel", cmd, cookie=owner)
assert not send("sync", sync)["command"]
send("enqueue", request, cookie=guest)
cmd["job"] = view()["queue"][0]["id"]
send("accept", cmd | console)
assert send("sync", sync)["command"]["id"] == cmd["job"]
send("sync", sync | cmd | dict(outcome="done", games={"snake":257}))
assert view()["games"] == {"snake":257} and view()["online"]
assert view()["queue"][0]["state"] == "done"
assert not send("pending", console)["command"]
print("ok   Companion permissions, decisions, cancellation, redelivery, storage and inventory")
