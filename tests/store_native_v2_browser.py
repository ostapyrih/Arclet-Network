"""Load /store/ against the actual signed Go v2 proxy with local fixtures."""
import os
from urllib.parse import urlparse

from playwright.sync_api import expect, sync_playwright
from catalog_browser_fixture import use_v1_catalog

base = os.environ["ARCLET_TEST_V2_URL"]
downloads = []
legacy_requests = []
errors = []
with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.environ["CHROMIUM"],
                                 args=["--no-sandbox", "--disable-gpu", "--no-zygote", "--single-process"])
    page = browser.new_page(viewport=dict(width=390, height=840))
    page.set_default_timeout(15_000)
    page.on("pageerror", lambda error: errors.append(str(error)))
    def route(request):
        url = request.request.url
        if url.startswith(base + "/"):
            return request.continue_()
        if "/v1/" in url and url.startswith("https://ostapyrih.github.io/Arclet-Store/"):
            legacy_requests.append(urlparse(url).path)
        if url.endswith(".arc"):
            downloads.append(url)
        return request.abort()
    page.route("**/*", route)
    page.add_init_script("localStorage.setItem('arclet-language','en')")
    page.goto(base + "/store/", wait_until="domcontentloaded")
    expect(page.get_by_role("heading", name="Big Native Game").first).to_be_visible()
    expect(page.get_by_text("Catalog preview only. Installation is not available here.").first).to_be_visible()
    expect(page.get_by_role("button", name="Install", exact=True)).to_have_count(0)
    page.goto(base + "/store/#native-128", wait_until="domcontentloaded")
    expect(page.get_by_role("heading", name="Big Native Game")).to_be_visible()
    expect(page.locator("dd").get_by_text("128 MiB", exact=True)).to_be_visible()
    expect(page.get_by_role("button", name="Install", exact=True)).to_have_count(0)
    assert page.request.post(base + "/test/change?detail=bad").status == 204
    page.reload(wait_until="domcontentloaded")
    expect(page.get_by_role("alert").get_by_text("Could not load this listing.")).to_be_visible()
    expect(page.get_by_role("button", name="Install", exact=True)).to_have_count(0)
    assert page.request.post(base + "/test/change?index=bad").status == 204
    page.reload(wait_until="domcontentloaded")
    expect(page.get_by_role("alert").get_by_text("The catalog is unavailable.")).to_be_visible()
    expect(page.get_by_role("heading", name="Big Native Game")).to_have_count(0)
    assert not legacy_requests, legacy_requests
    assert not downloads, downloads
    assert not errors, errors

    # An already-open legacy Ask modal cannot survive catalog rollout or
    # enqueue anything after signed v2 replaces the page's current edition.
    rolling = browser.new_page(viewport=dict(width=390, height=840))
    rolling.set_default_timeout(15_000)
    rolling.route("**/*", lambda r: r.continue_() if r.request.url.startswith(base+"/") else r.abort())
    use_v1_catalog(rolling, [dict(id="native-128",name={"en":"Legacy Small Game"},size=1024,version="0.2.8")])
    rolling.add_init_script("localStorage.setItem('arclet-language','en')")
    rolling.clock.install()
    assert rolling.request.post(base + "/test/change?legacy=on").status == 204
    rolling.goto(base + "/store/#native-128", wait_until="domcontentloaded")
    expect(rolling.get_by_role("heading",name="Legacy Small Game")).to_be_visible()
    rolling.get_by_role("button",name="Install",exact=True).click()
    picker=rolling.get_by_role("dialog",name="Where do you want to install?")
    expect(picker).to_be_visible()
    picker.get_by_role("radio",name="SD",exact=True).check()
    expect(picker.get_by_role("button",name="Install")).to_be_enabled()
    assert rolling.request.post(base + "/test/change").status == 204
    rolling.clock.fast_forward(31_000)
    rolling.evaluate("window.dispatchEvent(new Event('online'))")
    expect(rolling.get_by_role("heading",name="Big Native Game")).to_be_visible()
    expect(picker).to_have_count(0)
    expect(rolling.get_by_role("button",name="Install",exact=True)).to_have_count(0)
    browser.close()
    print("ok real /store/ read-only signed 128 MiB listing; corrupt index/detail show errors with no fallback or install")
