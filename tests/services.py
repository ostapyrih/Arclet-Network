"""Private project, test queue, service isolation and responsive pages on disposable Compose."""
import os
import secrets
import subprocess
from identity import PORT, send
from playwright.sync_api import sync_playwright


def sql(query):
    subprocess.run(["docker","compose","exec","-T","db","psql","-v","ON_ERROR_STOP=1",
                    "-U","arclet","-Atc",query],check=True)


def main():
    key=secrets.token_hex(5)
    game='demo-'+key
    login=dict(nick='D'+key,password=secrets.token_hex(12))
    device=dict(device=secrets.token_hex(32),slot=0)
    auth=device|dict(token=send("register",device|login)["token"])
    cookie=send("login",login)["cookie"]
    other=send("register",dict(nick='G'+key,password=secrets.token_hex(12)))["cookie"]
    console=send("devices",{},cookie=cookie)["devices"][0]["number"]
    send("developer",dict(action="create",game=game,titleEN="Orbital Garden"),cookie=cookie)
    digest=secrets.token_hex(64)
    sql(f"""INSERT INTO developer_builds(project,version,bytes,architectures,sha512,policy)
        VALUES('{game}',1024,7512,'ESP32, ESP32-S3 + WASM','{digest}',1392576527);
        INSERT INTO session_policy VALUES('{game}',1024,8,true,true,true,true);
        INSERT INTO service_usage VALUES('{game}',date_trunc('month',now()),'fixture',120000000000,4,2100,4500,5,7000000,8,2);
        INSERT INTO cloud_saves(owner_id,game,value,checksum,device)
        SELECT id,'{game}',decode('415243530100','hex'),'test','local' FROM accounts WHERE nick='{login["nick"]}'""")
    req=dict(action="testConsole",game=game,code=digest,console=console)
    send("developer",req,401,other)
    job=send("developer",req,cookie=cookie)["next"]
    sync=auth|dict(action="home",games={})
    assert not send("sync",sync).get("command")
    picked=send("sync?java=1&tests=1",sync)
    assert picked["owner"] and picked["command"]["hash"]==digest
    send("package",auth|dict(operation="test",game=game,code="a"*128,job=job),401)
    send("sync",sync|dict(job=job,outcome="failed",detail="declined"))
    assert not send("usage",dict(game=game),cookie=other).get("usage")
    usage=send("usage",dict(game=game),cookie=cookie)["usage"][0]
    assert usage["Services"]["versions"][0]["capacity"]==8 and usage["Stored"]==6
    send("social",auth|dict(action="consoleInstall",text=game,version=1024))
    activity=send("social",auth|dict(action="play",text=game,version=1024))["next"]
    send("social",auth|dict(action="playEnd",job=activity,cursor=120))
    v=send("store-analytics",dict(game=game),cookie=cookie)["storeAnalytics"][0]["versions"][0]
    assert v["avg_seconds"]==120 and v["installs"]==1
    with sync_playwright() as pw:
        browser=pw.chromium.launch(executable_path=os.getenv("CHROMIUM","/usr/bin/chromium"))
        page=browser.new_page()
        page.set_default_timeout(6000)
        if os.getenv("ARCLET_TEST_UK"):
            page.add_init_script("localStorage.setItem('arclet-language','uk')")
        name,value=cookie.split("=",1)
        page.context.add_cookies([dict(name=name,value=value,domain="127.0.0.1",path="/",secure=True)])
        for view,selector in [("services",".svc-data"),("analytics",".svc-line"),("builds",".release-build")]:
            page.goto(f"http://127.0.0.1:{PORT}/developer/games/{game}/?view={view}")
            page.locator(selector).first.wait_for()
            for width in [1280,360]:
                page.set_viewport_size({"width":width,"height":920})
                if view=="services":
                    for tab in ["storage","runtime","matches"]:
                        page.locator(f'a[href="#{tab}"]').click()
                        assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
                if view=="builds" and width==1280:
                    page.locator(".release-build > summary").first.click()
                    page.locator(".dev-test summary").first.click()
                assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
                if "ARCLET_SCREENSHOTS" in os.environ:
                    page.screenshot(path=f"/tmp/{view}{width}.png",full_page=True)
        browser.close()
    print("ok   owner consent queue, analytics, services, mobile and desktop")


if __name__=="__main__":
    main()
