"""Check the real writer's >128 MiB signed detail through Go and the browser."""
import os
from playwright.sync_api import expect, sync_playwright

base = os.environ["ARCLET_TEST_CATALOG_URL"]
with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.environ["CHROMIUM"],
                                 args=["--no-sandbox", "--disable-gpu", "--disable-software-rasterizer"])
    page = browser.new_page(viewport=dict(width=390, height=840))
    page.route("**/*", lambda route: route.continue_() if route.request.url.startswith(base + "/") else route.abort())
    page.add_init_script("localStorage.setItem('arclet-language','en')")
    with page.expect_response(lambda r: r.url.endswith("/games/game-3.json")) as response:
        page.goto(base + "/store/#game-3", wait_until="domcontentloaded")
    assert response.value.status == 200 and response.value.json()["game"]["size"] == 134217729
    expect(page.get_by_role("link", name="Sign in to install")).to_be_visible()
    expect(page.get_by_role("alert")).to_have_count(0)
    browser.close()
    print("ok: actual publisher bytes for 128 MiB + 1 verified through Network and mounted in Store")
