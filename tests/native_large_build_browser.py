"""Real Developer Console file picker -> local HTTPS -> disposable PostgreSQL."""
import hashlib
import itertools
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time
from urllib.request import urlopen

from websockets.sync.client import connect

BASE = os.environ["ARCLET_TEST_URL"]
DOWNLOAD_HASH = os.environ["ARCLET_TEST_SHA512"]
PICKER = "input[type=file][accept='.arc']"


def wait_until(fn, stage, timeout=60):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        if result := fn():
            return result
        time.sleep(0.1)
    raise AssertionError("timed out: " + stage)


with tempfile.TemporaryDirectory(prefix="arclet-build-browser-") as work:
    profile = Path(work) / "profile"
    downloads = Path(work) / "downloads"
    downloads.mkdir()
    with (Path(work) / "browser.log").open("w+") as browser_log:
        proc = subprocess.Popen(
            [os.environ["CHROMIUM"], "--headless", "--no-sandbox", "--disable-gpu",
             "--disable-background-networking", "--no-proxy-server",
             "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1",
             "--ignore-certificate-errors-spki-list=" + os.environ["ARCLET_TEST_SPKI"],
             "--remote-debugging-port=0", "--user-data-dir=" + str(profile), "about:blank"],
            stdout=browser_log, stderr=browser_log,
        )
        try:
            active = profile / "DevToolsActivePort"
            wait_until(active.exists, "launch local Chromium")
            port = active.read_text().splitlines()[0]
            with urlopen(f"http://127.0.0.1:{port}/json/list", timeout=5) as r:
                target = next(x for x in json.load(r) if x["type"] == "page")
            with connect(target["webSocketDebuggerUrl"], open_timeout=10, close_timeout=2,
                         max_size=1 << 20) as ws:
                # Do not subscribe to the Network domain. Chromium serves the
                # normal browser request body directly, not through DevTools.
                seq = itertools.count(1)

                def cdp(method, **params):
                    number = next(seq)
                    ws.send(json.dumps(dict(id=number, method=method, params=params)))
                    while (reply := json.loads(ws.recv(timeout=10))).get("id") != number:
                        pass
                    assert "error" not in reply, reply.get("error")
                    return reply.get("result")

                def js(expr):
                    answer = cdp("Runtime.evaluate", expression=expr, returnByValue=True)
                    assert not answer.get("exceptionDetails"), answer
                    return answer["result"].get("value")

                def pick(file):
                    root = cdp("DOM.getDocument")["root"]["nodeId"]
                    node = cdp("DOM.querySelector", nodeId=root, selector=PICKER)["nodeId"]
                    assert node, "no .arc picker"
                    cdp("DOM.setFileInputFiles", nodeId=node, files=[file])

                def text(value):
                    return js(f"document.body?.innerText.includes({json.dumps(value)})")

                cdp("Storage.setCookies", cookies=[dict(
                    url=BASE + "/", name=os.environ["ARCLET_TEST_COOKIE_NAME"], secure=True, httpOnly=True,
                    value=os.environ["ARCLET_TEST_COOKIE"])])
                cdp("Browser.setDownloadBehavior", behavior="allow", downloadPath=str(downloads))
                cdp("Page.navigate", url=BASE + "/developer/games/test-game/?view=builds")
                wait_until(lambda: text("One .arc package built with the pinned SDK, up to 128 MiB"),
                           "authenticated owner negotiated 128 MiB cap")
                pick(os.environ["ARCLET_TEST_TOO_LARGE"])
                wait_until(lambda: text("Choose one .arc file up to 128 MiB."), "oversize local validation")
                wait_until(lambda: js(f"!document.querySelector({json.dumps(PICKER)}).disabled"), "picker ready")
                pick(os.environ["ARCLET_TEST_ARC"])
                wait_until(lambda: text("Owner-only archive"), "private exact-size browser upload", timeout=120)
                item = "#build-" + DOWNLOAD_HASH
                assert js(f"!!document.querySelector({json.dumps(item)})"), "wrong digest in browser build entry"
                assert not js(f"[...document.querySelectorAll('{item} button')].some(b=>b.textContent.includes('Submit for review'))")
                js(f"document.querySelector('{item} summary').click(); document.querySelector('{item} a[href*=\"/builds/\"]').click()")
                target_file = downloads / "test-game.arc"
                wait_until(target_file.exists, "exact browser download", timeout=120)
                with target_file.open("rb") as f:
                    assert hashlib.file_digest(f, "sha512").hexdigest() == DOWNLOAD_HASH
                print("ok real browser picked private 128 MiB .arc, rejected 128 MiB + 1, and downloaded exact SHA-512")
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
