"""Authenticated usage and dashboard integration on disposable Compose only."""
import os
import secrets
import subprocess
from playwright.sync_api import sync_playwright
from identity import PORT, send


def sql(statement):
    return subprocess.check_output(["docker", "compose", "exec", "-T", "db",
        "psql", "-v", "ON_ERROR_STOP=1", "-U", "arclet", "-Atc", statement], text=True)


def profile():
    return dict(nick="D"+secrets.token_hex(6), password=secrets.token_hex(16))


owner, guest = profile(), profile()
cookie = send("register", owner)["cookie"]
other = send("register", guest)["cookie"]
game = "test-"+secrets.token_hex(6)
subprocess.run(["./developer-access.sh", "grant", game, owner["nick"]], check=True)
send("usage", {}, 401)
send("usage", {"code": "2026-99"}, 409, cookie)
assert not send("usage", dict(game=game), cookie=other).get("usage")
assert send("usage", {}, cookie=cookie)["usage"][0]["Minutes"] == 0

# Cloud bytes count toward storage without disclosing save contents.
sql(f"""INSERT INTO cloud_saves(owner_id,game,value,checksum,device)
 SELECT id,'{game}',decode('415243530100','hex'),'test','local' FROM accounts WHERE nick='{owner["nick"]}'""")
assert send("usage", {}, cookie=cookie)["usage"][0]["Stored"] == 6

# Two separate metering periods, including a peak that must not be added.
sql(f"""INSERT INTO service_usage VALUES
 ('{game}','2024-02-01','a',60000000000,2,31,32,7,500000000,1,2),
 ('{game}','2024-02-01','b',120000000000,1,60,61,3,2000000000,2,1)""")
row = send("usage", {"code": "2024-02"}, cookie=cookie)["usage"][0]
assert row["Minutes"] == 3 and row["Peak"] == 2 and row["AvgCCU"] == 3/(29*1440)
assert row["Calls"] == 10 and row["ComputeSeconds"] == 2.5
assert row["Reads"] == row["Writes"] == 3 and row["Ingress"] == 91 and row["Egress"] == 93
with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv("CHROMIUM", "/usr/bin/chromium"))
    page = browser.new_page(viewport={"width":360,"height":740})
    # Phase 9 exposes Store analytics here. Service counters remain API-only.
    url=f"http://127.0.0.1:{PORT}/developer/analytics/"
    name,value=cookie.split("=",1)
    page.context.add_cookies([dict(name=name,value=value,domain="127.0.0.1",path="/",secure=True)])
    page.goto(url)
    page.get_by_text(game,exact=True).wait_for(timeout=10000)
    for width in [360,1280]:
        page.set_viewport_size({"width":width,"height":800})
        assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    page.context.clear_cookies()
    page.reload()
    page.locator("input[name=nick]").wait_for(timeout=10000)
    assert not page.get_by_text(game,exact=True).count()
    browser.close()
subprocess.run(["./developer-access.sh", "revoke", game, owner["nick"]], check=True)
assert not send("usage", dict(game=game), cookie=cookie).get("usage")
print("ok   game ownership, UTC report, monthly totals, mobile and desktop dashboard")
