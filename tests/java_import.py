"""Local Compose only. Pass a test MIDlet JAR as the first argument."""
import http.client
import json
import os
import secrets
import subprocess
import sys
import time
from pathlib import Path
from playwright.sync_api import sync_playwright
from identity import PORT, send

def sql(query):
    return subprocess.check_output(["docker","compose","exec","-T","db","psql","-U","arclet",
                                    "-At","-c",query],text=True).strip()

def package(auth, job, expected=200):
    conn=http.client.HTTPConnection("127.0.0.1",PORT,timeout=30)
    conn.request("POST","/api/v1/id/package",json.dumps(auth|dict(job=job)),
                 {"Content-Type":"application/json"})
    response=conn.getresponse()
    data=response.read()
    conn.close()
    assert response.status==expected, response.status
    return data

def account(device,slot):
    login=dict(nick="Java"+secrets.token_hex(5), password=secrets.token_hex(12))
    session=dict(device=device,slot=slot)
    token=send("register",login|session)["token"]
    return login,session|dict(token=token)

login,console=account(secrets.token_hex(32),0)
_,other=account(secrets.token_hex(32),0)
guest,_=account(console["device"],1)
sync=console|dict(games={},free=4000000,firmware="test")
jar=Path(sys.argv[1]).read_bytes()
with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv("CHROMIUM","/usr/bin/chromium"))
    page=browser.new_page(viewport={"width":360,"height":740})
    page.set_default_timeout(60000)
    def signin(login):
        page.goto(f"http://127.0.0.1:{PORT}/id/")
        for name,value in login.items():
            page.locator(f'input[name="{name}"]').fill(value)
        page.get_by_role("button",name="Увійти",exact=True).click()
        page.locator('input[type=file]').wait_for()
    def upload(name,data,screen="",status=200):
        page.locator("input[type=file]").set_input_files(dict(name=name,mimeType="application/octet-stream",buffer=data))
        if screen:
            page.get_by_placeholder("Авто").fill(screen)
        if name.endswith(".j2p"):
            assert not page.get_by_placeholder("Авто").count()
        with page.expect_response("**/id/import?console=*") as wait:
            page.get_by_role("button",name="Додати гру" if name.endswith(".jar") else "Запросити встановлення").click()
        assert wait.value.status==status,wait.value.status
        if status==200:
            page.locator("form [role=status]").filter(has_text="черги" if name.endswith(".jar") else "власнику").wait_for()
        assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
    signin(login)
    packages=[]
    for screen in ["","128x128"]:
        upload("demo.jar",jar,screen)
        assert not send("sync",sync)["command"]  # older firmware cannot claim Java imports
        cmd=send("sync?java=1",sync)["command"]
        job=cmd["id"]
        assert cmd["operation"]=="import" and cmd["game"].startswith("java-")
        package(other,job,401)
        blob=package(console,job)
        assert blob.startswith(b"J2PK") and blob==package(console,job)
        packages.append(blob)
        send("sync?java=1",sync|dict(job=job,outcome="done"))
        package(console,job,401)
        assert sql(f"SELECT package IS NULL FROM commands WHERE id={job}")=="t"
    assert packages[0]!=packages[1]
    page.get_by_role("button",name="Вийти",exact=True).click()
    page.locator('input[name=nick]').wait_for()
    signin(guest)
    upload("broken.j2p",blob[:-1],status=409)
    upload("demo.j2p",blob)
    assert not send("sync?java=1",sync)["command"]
    job=send("pending",console)["command"]["id"]
    package(console,job,401)
    send("accept",console|dict(job=job))
    assert send("sync?java=1",sync)["command"]["id"]==job
    assert package(console,job)==blob
    sql(f"UPDATE commands SET expires=now()-interval '1 second' WHERE id={job}")
    package(console,job,401)
    for _ in range(35):
        if sql(f"SELECT package IS NULL AND detail='expired' FROM commands WHERE id={job}")=="t":
            break
        time.sleep(2)
    else:
        raise AssertionError("package cleanup")
    browser.close()
    print("ok   Java ME WASM, profiles, J2P, owner approval, private download, retry, acknowledgement and expiry")
