"""Two consoles, shared profiles and account-scoped progress on local Compose."""
import secrets
from identity import send

def create(device, slot):
    login = dict(nick="A"+secrets.token_hex(6), password=secrets.token_hex(12))
    session = dict(device=device, slot=slot)
    token = send("register", login | session)["token"]
    return login, session | dict(token=token)

device = secrets.token_hex(32)
login, a = create(device, 0)
guest, b = create(device, 1)
other, c = create(device, 2)
cookie = send("login", login)["cookie"]
second = dict(device=secrets.token_hex(32), slot=2)
second["token"] = send("login", login | second)["token"]
sync = dict(firmware="0.1.12", free=42, games={}, pull=True)
award = dict(game="snake", code="eat", title="Яблука", goal=5, progress=2)
first = send("sync", a | sync | dict(award=award))
assert first["award"] == award
assert "award" not in send("sync", b | sync)
assert send("sync", second | sync)["award"] == award
sync["cursor"] = first["next"]
assert "award" not in send("sync", a | sync | dict(award=award))
done = award | dict(progress=5)
send("sync", second | sync | dict(award=done))
assert send("sync", a | sync | dict(award=award))["award"] == done
send("detach", {}, 401, cookie)
assert [i["nick"] for i in send("links", a)["items"]] == [guest["nick"], other["nick"]]
send("detach", a, 409)
send("detach", a | dict(nick=login["nick"]), 409)
send("detach", a | dict(nick=other["nick"]))
send("me", a, 401)
assert not send("me", b)["owner"] and send("me", c)["owner"]
assert "nick" not in send("links", a)
rows = send("social", dict(action="awards"), cookie=cookie)["items"]
assert len(rows) == 1 and rows[0]["text"].endswith("5/5")
send("detach", b)
send("detach", c)
assert send("me", create(device, 0)[1])["owner"]
print("Achievements, replay, owner choice and reuse passed")
