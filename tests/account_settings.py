"""Browser-session account settings, against a disposable local network only."""
from concurrent.futures import ThreadPoolExecutor
from http.client import HTTPConnection
import json
import secrets

from identity import PORT, send


def account(op, payload, cookie="", headers=None):
    con = HTTPConnection("127.0.0.1", PORT, timeout=30)
    try:
        con.request("POST", "/api/v1/id/" + op, json.dumps(payload),
                    {"Content-Type": "application/json", "Cookie": cookie, **(headers or {})})
        response = con.getresponse()
        data = json.loads(response.read())
        assert response.getheader("Cache-Control") == "no-store"
        assert not {"token", "password", "recovery"} & data.keys()
        cookie_header = response.getheader("Set-Cookie")
        if cookie_header:
            assert all(flag in cookie_header for flag in ("Secure", "HttpOnly", "SameSite=Strict", "Path=/"))
            data["cookie"] = cookie_header.split(";")[0]
        return response.status, data
    finally:
        con.close()


def cli_request(action, payload):
    con = HTTPConnection("127.0.0.1", PORT, timeout=30)
    try:
        con.request("POST", "/api/v1/developer/cli/" + action, json.dumps(payload),
                    {"Content-Type": "application/json"})
        response = con.getresponse()
        assert response.status == 200
        return json.loads(response.read())
    finally:
        con.close()


def make_account(prefix, email=""):
    nick = prefix + secrets.token_hex(5)
    password = secrets.token_hex(16)
    account_data = send("register", {"nick": nick, "password": password, "email": email})
    return nick, password, account_data


def main():
    nick, password, first = make_account("Ac", "initial@example.test")
    other_nick, _, other = make_account("Other")
    cookie, peer = first["cookie"], other["cookie"]
    assert account("account-settings", {})[0] == 401
    assert account("account-settings", {}, cookie, {"Sec-Fetch-Site": "cross-site"})[0] == 403
    assert account("account-settings", {}, cookie, {"Sec-Fetch-Site": "same-site"})[0] == 403
    assert account("account-settings", {}, cookie, {"Origin": "https://example.test"})[0] == 403
    assert account("account-settings", {}, cookie, {"Origin": f"http://127.0.0.1:{PORT}"}) == (
        200, {"nick": nick, "display_name": "", "email": "initial@example.test"})
    assert account("account-settings", {}, peer) == (200, {"nick": other_nick, "display_name": "", "email": ""})
    assert account("account-profile", {"display_name": "A", "email": "", "nick": other_nick}, cookie)[0] == 400
    assert account("account-profile", {"display_name": ""}, cookie) == (400, {"error": "invalid"})
    assert account("account-profile", {"display_name": "Ж" * 65, "email": ""}, cookie) == (
        400, {"error": "invalid_name"})
    assert account("account-profile", {"display_name": "A\u202eB", "email": ""}, cookie) == (
        400, {"error": "invalid_name"})
    assert account("account-profile", {"display_name": "A", "email": "Name <a@example.test>"}, cookie) == (
        400, {"error": "invalid_email"})
    assert account("account-profile", {"display_name": " Aня 👩‍💻 ", "email": " me@example.test "}, cookie) == (
        200, {"nick": nick, "display_name": "Aня 👩‍💻", "email": "me@example.test"})
    assert account("account-settings", {}, cookie)[1]["email"] == "me@example.test"
    assert not {"display_name", "email"} & send("me", {}, cookie=cookie).keys()
    visited = send("social", {"action": "profile", "nick": nick}, cookie=peer)["items"][0]
    assert not {"display_name", "email"} & visited.keys()
    assert account("account-profile", {"display_name": "", "email": ""}, cookie) == (
        200, {"nick": nick, "display_name": "", "email": ""})

    existing_browser = send("login", {"nick": nick, "password": password})["cookie"]
    console = {"device": secrets.token_hex(32), "slot": 0}
    console_token = send("login", console | {"nick": nick, "password": password})["token"]
    cli = cli_request("start", {})
    send("developer", {"action": "cliApprove", "code": cli["code"]}, cookie=cookie)
    assert cli_request("poll", {"ticket": cli["ticket"]})["nick"] == nick
    cli_logins = send("developer", {"action": "cliTokens"}, cookie=cookie)["developer"]
    assert len(cli_logins) == 1
    # A linked console credential is not accepted on these browser-only routes.
    assert account("account-settings", {}, "__Host-arclet=" + console_token)[0] == 401
    assert account("account-settings", console | {"token": console_token}, cookie)[0] == 400
    assert account("account-password", {"current_password": "wrong-password", "new_password": "otherwise-valid"}, cookie) == (
        403, {"error": "incorrect_password"})
    assert account("account-password", {"current_password": password, "new_password": "Я" * 32}, cookie) == (
        400, {"error": "invalid_password_length"})
    assert send("me", {}, cookie=existing_browser)["nick"] == nick

    def change(new_password):
        return new_password, account("account-password", {"current_password": password, "new_password": new_password}, cookie)

    with ThreadPoolExecutor(max_workers=2) as pool:
        concurrent = list(pool.map(change, ["new-pass-" + secrets.token_hex(10), "other-pass-" + secrets.token_hex(10)]))
    assert sorted(response[0] for _, response in concurrent) == [200, 401], [r[0] for _, r in concurrent]
    new_password, (_, result) = next(item for item in concurrent if item[1][0] == 200)
    new_cookie = result["cookie"]
    assert new_cookie != cookie
    assert account("account-settings", {}, cookie)[0] == 401
    assert account("account-settings", {}, existing_browser)[0] == 401
    assert account("account-settings", {}, new_cookie)[1]["nick"] == nick
    assert account("account-settings", {}, peer)[1]["nick"] == other_nick
    send("login", {"nick": nick, "password": password}, 401)
    send("login", {"nick": nick, "password": new_password})
    assert send("me", console | {"token": console_token})["nick"] == nick
    assert cli_request("poll", {"ticket": cli["ticket"]})["nick"] == nick
    assert send("developer", {"action": "cliTokens"}, cookie=new_cookie)["developer"] == cli_logins
    recovered = send("recover", {"nick": nick, "recovery": first["recovery"], "password": secrets.token_hex(15)})
    assert recovered["recovery"] != first["recovery"]

    print("ok   private profile read/update, immutable nick, password race/rotation, session isolation and recovery")


if __name__ == "__main__":
    main()
