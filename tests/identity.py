"""Integration smoke test against an isolated local Compose project only."""
import concurrent.futures
import http.client
import json
import os
import secrets

PORT = int(os.environ.get("API_PORT", "8787"))


def send(op, data, expected=200, cookie=""):
    conn = http.client.HTTPConnection("127.0.0.1", PORT, timeout=30)
    conn.request("POST", "/api/v1/id/" + op, json.dumps(data),
                 {"Content-Type": "application/json", "Cookie": cookie})
    response = conn.getresponse()
    content = json.loads(response.read())
    conn.close()
    assert response.status == expected, (op, response.status, content.get("error"))
    assert response.getheader("Cache-Control") == "no-store"
    if expected != 200:
        assert not {"token", "nick", "recovery"} & content.keys()
    header = response.getheader("Set-Cookie")
    if header:
        assert "Secure" in header and "HttpOnly" in header and "SameSite=Strict" in header
        assert "token" not in content
        content["cookie"] = header.split(";")[0]
    return content


def run():
    nick = "Owner_" + secrets.token_hex(4)
    login = dict(nick=nick, password=secrets.token_hex(12))
    console = dict(device=secrets.token_hex(32), slot=0)
    owner = send("register", console | login)
    assert owner["owner"] and len(owner["recovery"]) == 32
    send("register", login | dict(nick=nick.lower()), 409)
    auth = console | dict(token=owner["token"])
    assert send("me", auth)["nick"] == nick and "avatar" not in send("me", auth)
    send("me", auth | dict(slot=1), 401)
    send("me", auth | dict(device=secrets.token_hex(32)), 401)
    other = console | dict(slot=1)
    guest = dict(nick="B" + secrets.token_hex(5), password=secrets.token_hex(12))
    web = send("register", guest | dict(email="player@example.org"))
    cookie = web["cookie"]
    assert web["avatar"] == "0"
    assert send("me", {}, cookie=cookie)["avatar"] == "0"
    avatar = "e" * 144
    send("social", dict(action="avatar", text=avatar), cookie=cookie)
    assert send("me", {}, cookie=cookie)["avatar"] == avatar
    assert send("login", guest)["avatar"] == avatar
    assert "avatar" not in send("devices", {}, cookie=cookie)
    send("me", {}, 401)
    pair = send("start", other)
    poll = other | dict(ticket=pair["ticket"])
    assert "nick" not in send("poll", poll)
    send("approve", {"code": pair["code"]}, 401)
    send("approve", {"code": pair["code"]}, cookie=cookie)
    send("approve", {"code": pair["code"]}, 401, cookie)
    assert send("poll", poll)["nick"] == guest["nick"]
    send("finish", poll | dict(nick=nick), 401)
    finish = poll | dict(nick=guest["nick"])
    linked = send("finish", finish)
    assert not linked["owner"]
    send("finish", finish, 401)
    send("login", console | guest, 409)
    send("login", other | login, 409)
    assert send("me", auth)["owner"]
    second = dict(device=secrets.token_hex(32), slot=3)
    account = send("login", second | login)
    assert account["owner"]
    webowner = send("login", login)["cookie"]
    pending = send("start", second)
    send("approve", dict(code=pending["code"]), cookie=webowner)
    reset = dict(nick=nick, recovery=owner["recovery"], password=secrets.token_hex(14))
    fresh = send("recover", console | reset)
    assert fresh["recovery"] != owner["recovery"] and fresh["owner"] and "avatar" not in fresh
    send("recover", reset, 401)
    send("login", login, 401)
    send("me", auth, 401)
    send("me", {}, 401, webowner)
    send("me", second | dict(token=account["token"]), 401)
    send("poll", second | dict(ticket=pending["ticket"]), 401)
    assert send("me", other | dict(token=linked["token"]))["nick"] == guest["nick"]
    send("logout", {}, cookie=cookie)
    send("me", {}, 401, cookie)
    send("logout", other | dict(token=linked["token"]))
    send("me", other | dict(token=linked["token"]), 401)
    # Both profiles race on a brand new device. Exactly one must become owner.
    device = secrets.token_hex(32)
    users = [guest, dict(nick=nick, password=reset["password"])]
    with concurrent.futures.ThreadPoolExecutor(2) as pool:
        results = list(pool.map(lambda i: send("login", users[i] | dict(device=device, slot=i)), range(2)))
    assert sum(r["owner"] for r in results) == 1
    recovery_account = send("register", dict(nick="Recover_" + secrets.token_hex(4), password=secrets.token_hex(12)))
    before = recovery_account["cookie"]
    send("social", dict(action="avatar", text=avatar), cookie=before)
    web_reset = send("recover", dict(nick=recovery_account["nick"], password=secrets.token_hex(14),
                                     recovery=recovery_account["recovery"]))
    assert "avatar" not in web_reset and web_reset["recovery"] != recovery_account["recovery"]
    assert send("me", {}, cookie=web_reset["cookie"])["avatar"] == avatar
    send("me", {}, 401, before)

    print("ok   Arclet ID registration, pairing, replay, isolation, recovery, ownership race")


if __name__ == "__main__":
    run()
