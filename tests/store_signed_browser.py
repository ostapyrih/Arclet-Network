"""Load /store/ against the actual signed Go v1 proxy with local fixtures."""
import os
from urllib.parse import urlparse

from playwright.sync_api import expect, sync_playwright

base = os.environ["ARCLET_TEST_CATALOG_URL"]
downloads = []
legacy_requests = []
errors = []
with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.environ["CHROMIUM"],
                                 args=["--no-sandbox", "--disable-gpu", "--disable-software-rasterizer"])
    page = browser.new_page(viewport=dict(width=390, height=840))
    page.set_default_timeout(15_000)
    page.on("pageerror", lambda error: errors.append(str(error)))
    def route(request):
        url = request.request.url
        if url.startswith("https://ostapyrih.github.io/Arclet-Store/") or "/native-v2/" in url:
            legacy_requests.append(urlparse(url).path)
        if url.endswith(".arc"):
            downloads.append(url)
        if url.startswith(base + "/"):
            return request.continue_()
        return request.abort()
    page.route("**/*", route)
    page.add_init_script("localStorage.setItem('arclet-language','en')")
    page.goto(base + "/store/", wait_until="domcontentloaded")
    expect(page.get_by_role("heading", name="Big Native Game").first).to_be_visible()
    page.goto(base + "/store/#native-128", wait_until="domcontentloaded")
    expect(page.get_by_role("heading", name="Big Native Game")).to_be_visible()
    expect(page.locator("dd").get_by_text("128 MiB", exact=True)).to_be_visible()
    install=page.get_by_role("button", name="Install", exact=True)
    install.click()
    picker=page.get_by_role("dialog",name="Where do you want to install?")
    picker.get_by_role("radio",name="SD",exact=True).check()
    with page.expect_response(lambda r:r.url.endswith("/api/v1/id/enqueue")) as receipt:
        picker.get_by_role("button",name="Install").click()
    assert receipt.value.status==200, (receipt.value.status, receipt.value.text())
    # Open a second dialog, then change revision while the same ID/version remains present.
    # No online/refresh event: the server must check the edition on admission.
    install.click()
    expect(picker).to_be_visible()
    assert page.request.post(base + "/test/change?edition=second").status == 204
    picker.get_by_role("radio",name="SD",exact=True).check()
    with page.expect_response(lambda r:r.url.endswith("/api/v1/id/enqueue")) as stale:
        picker.get_by_role("button",name="Install").click()
    assert stale.value.status == 412, stale.value.text()
    expect(picker).to_have_count(0)
    expect(install).to_be_enabled()
    assert page.request.post(base + "/test/change?detail=bad").status == 204
    page.reload(wait_until="domcontentloaded")
    expect(page.get_by_role("alert").filter(has_text="The catalog is unavailable.")).to_be_visible()
    expect(page.get_by_role("button", name="Install", exact=True)).to_have_count(0)
    assert page.request.post(base + "/test/change?index=bad").status == 204
    page.reload(wait_until="domcontentloaded")
    expect(page.get_by_role("alert").filter(has_text="The catalog is unavailable.")).to_be_visible()
    expect(page.get_by_role("heading", name="Big Native Game")).to_have_count(0)
    assert not legacy_requests, legacy_requests
    assert not downloads, downloads
    assert not errors, errors

    browser.close()
    print("ok: real signed 128 MiB Store, one healthy enqueue, stale modal cancellation, corrupt index/detail rejected without downgrade")
