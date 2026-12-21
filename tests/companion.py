"""Companion state machine on an isolated local database."""
import http.client
import secrets
import struct
import zlib
from identity import PORT, send
from catalog_browser_fixture import verified_listing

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
sync = console | dict(firmware="0.1.12", free=42, games={})
default = f"Arclet {number}"
assert view()["name"] == view(guest)["name"] == send("sync", sync)["value"] == default
# Capacities are device-observed, u64-safe within the web integer range, and
# visible only through the existing linked Console roster. Offline/legacy
# reports never turn old card data into a fresh snapshot.
vol = dict(internal=dict(state="mounted",total=2**20,free=0),sd=dict(state="mounted",total=2**35,free=2**34))
send("sync", sync | dict(storage=vol))
assert view()["storage"] == vol and view(guest)["storage"] == vol and view()["storageSeen"]
assert all("storage" not in d for d in send("devices",{},cookie=stranger)["devices"])
for state in ("unknown","unavailable","needs_format"):
    snapshot = vol | dict(sd=dict(state=state))
    send("sync", sync | dict(storage=snapshot))
    assert view()["storage"] == snapshot
for bad in (dict(state="mounted",free=2,total=1),dict(state="mounted",free=-1,total=1),
            dict(state="mounted",total=1),dict(state="unavailable",free=1)):
    send("sync", sync | dict(storage=vol | dict(sd=bad)),401)
send("sync", sync)
assert "storage" not in view() and "storageSeen" not in view() and view()["free"] == 42
rename = dict(console=number, action="rename", text="  Моя консоль  ")
send("console-name", rename, 401, stranger)
send("console-name", rename, 401, guest)
send("console-name", second | rename, 401)
assert send("console-name", rename, cookie=owner)["value"] == "Моя консоль"
assert send("console-name", console | dict(action="get"))["owner"]
assert not send("console-name", second | dict(action="get"))["owner"]
assert send("sync", sync)["value"] == "Моя консоль"
assert send("console-name", console | dict(action="rename", text="Pocket Arclet"))["value"] == "Pocket Arclet"
for bad in (" ", "ї"*25, "bad\nname"):
    send("console-name", console | dict(action="rename", text=bad), 409)
assert view()["name"] == view(guest)["name"] == "Pocket Arclet"
native_game,_,proof=verified_listing(PORT)
request = dict(console=number, game=native_game, operation="install",**proof)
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
send("sync", sync | cmd | dict(outcome="done", games={native_game:257}, titles={native_game:"Змійка","extra":"Not installed"}))
assert view()["games"] == {native_game:257} and view()["online"]
assert view()["titles"] == {native_game:"Змійка"}
assert view()["queue"][0]["state"] == "done"
assert not send("pending", console)["command"]
send("sync", sync | dict(games={native_game:257}))
assert view()["titles"] == {native_game:"Змійка"}
send("sync", sync)
assert view()["titles"] == {}

# The title survives a successful Java import on firmware that only reports IDs.
image = struct.pack("<4sII", b"AJ2I", 1, 104).ljust(104, b"\0")
header = bytearray(128)
struct.pack_into("<4sIII4sIII", header, 0, b"J2PK", 1, 132+len(image), 1,
                 b"AJSL", 1, len(image), zlib.crc32(image))
header[32:38] = b"Bounce"
struct.pack_into("<II", header, 112, 123, 0)
connection = http.client.HTTPConnection("127.0.0.1", PORT, timeout=30)
try:
    connection.request("POST", f"/api/v1/id/import?console={number}",
                       header + struct.pack("<I", len(image)) + image,
                       {"Content-Type": "application/octet-stream", "Cookie": owner})
    response = connection.getresponse()
    response.read()
    assert response.status == 200
finally:
    connection.close()
java = "java-0000007b"
task = view()["queue"][0]
assert task["game"] == java and task["title"] == "Bounce"
assert send("sync?java=1", sync)["command"]["id"] == task["id"]
send("sync?java=1", sync | dict(job=task["id"], outcome="done", games={java: 1}))
assert view()["titles"] == {java: "Bounce"}
print("ok   Companion permissions, decisions, cancellation, redelivery, storage and inventory")
