"""Developer Console drives the actual local owner/reviewer routes."""
import os
import sys
from urllib.parse import urlparse

from playwright.sync_api import expect, sync_playwright
from catalog_browser_fixture import use_v1_catalog

BASE = os.environ["ARCLET_ARCHIVE_TEST_URL"]
HASH = os.environ["ARCLET_ARCHIVE_TEST_SHA512"]
mode = sys.argv[1]
errors = []
with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.environ["CHROMIUM"],
                                 args=["--no-sandbox", "--disable-gpu", "--no-zygote", "--single-process",
                                       "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1",
                                       "--ignore-certificate-errors-spki-list=" + os.environ["ARCLET_ARCHIVE_TEST_SPKI"]])
    context = browser.new_context()
    context.add_cookies([dict(url=BASE + "/", name="__Host-arclet", secure=True, httpOnly=True,
                              value=os.environ["ARCLET_ARCHIVE_TEST_COOKIE"])])
    page = context.new_page()
    page.set_default_timeout(15_000)
    use_v1_catalog(page)
    page.on("pageerror", lambda exc: errors.append(str(exc)))
    page.add_init_script("localStorage.setItem('arclet-language','en')")

    def change(release_button, expected):
        with page.expect_response(lambda response: urlparse(response.url).path == "/api/v1/id/developer" and
                                  response.request.post_data_json.get("action") == expected) as response:
            release_button.click()
        assert response.value.status == 200, (response.value.status, response.value.text())

    if mode == "submit":
        page.goto(BASE + "/developer/games/test-game/?view=builds#build-" + HASH, wait_until="domcontentloaded")
        item = page.locator("#build-" + HASH)
        expect(item.get_by_text("Ready for Store review")).to_be_visible()
        change(item.get_by_role("button", name="Submit for review", exact=True), "submit")
        expect(page.get_by_text("Build submitted for review.")).to_be_visible()
    elif mode == "approve":
        page.goto(BASE + "/developer/review/", wait_until="domcontentloaded")
        item = page.locator(".dev-review").filter(has_text="Big resources")
        expect(item.get_by_role("link", name="Download build")).to_have_count(0)
        expect(item.get_by_text("Direct reviewer downloads and test installs", exact=False)).to_be_visible()
        change(item.get_by_role("button", name="Publish to Store", exact=True), "publish")
        expect(page.get_by_text("Release sent to GitHub Actions.")).to_be_visible()
    else:
        raise AssertionError("unexpected test step")
    assert not errors, errors
    browser.close()
    print("ok actual Developer Console " + mode)
