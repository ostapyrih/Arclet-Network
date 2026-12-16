"""Companion against local Compose with an offline catalog fixture."""
import base64
import os
import secrets
from catalog_browser_fixture import use_legacy_catalog
from playwright.sync_api import sync_playwright
from identity import PORT, send

device = secrets.token_hex(32)
login = dict(nick="Shop"+secrets.token_hex(5), password=secrets.token_hex(12))
console = dict(device=device, slot=0)
console["token"] = send("register", console | login)["token"]
guest = dict(nick="Guest"+secrets.token_hex(4), password=secrets.token_hex(12))
send("register", guest | dict(device=device, slot=1))
cookie = send("login", guest)["cookie"]
number = send("devices", {}, cookie=cookie)["devices"][0]["number"]
send("enqueue", dict(console=number, game="blocks", operation="install"), cookie=cookie)
sync = console | dict(games={}, firmware="0.1.13", free=500000)
assert not send("sync", sync)["command"]
icon = base64.b64encode(bytes([0xE0]) * 256).decode()
catalog = {"games": [
    dict(id="blocks", name={"en": "Blocks"}, version="1.0.0", genre="Puzzle",
         description={"en": "Stack the blocks."}, author="Arclet", size=1024, icon_base64=icon),
    dict(id="fallback", name={"en": "Fallback"}, version="1.0.0", genre="Arcade",
         description={"en": "Cover placeholder."}, author="Arclet", size=2048),
]}
with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv("CHROMIUM", "/usr/bin/chromium"),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page = browser.new_page(viewport={"width": 360, "height": 740})
    page.add_init_script("localStorage.setItem('arclet-language','uk')")
    page.route("https://ostapyrih.github.io/Arclet-Store/catalog.json", lambda route:
               route.fulfill(json=catalog, headers={"Access-Control-Allow-Origin":"*"}))
    origin = f"http://127.0.0.1:{PORT}"
    home = origin + "/store/"
    use_legacy_catalog(page)
    page.goto(home)
    banner_icon = page.locator(".banner .icon-art svg.game-icon")
    banner_icon.wait_for()
    assert page.locator(".shelf .tile .icon-art svg.game-icon").count() == 1
    assert page.locator(".shelf .tile svg.cover").count() == 1
    assert banner_icon.get_attribute("viewBox") == "0 0 16 16"
    pixels = banner_icon.locator("path")
    assert pixels.count() == 1 and pixels.get_attribute("fill") == "rgb(224 0 0)"
    assert pixels.get_attribute("d").count("M") == 256
    page.get_by_role("link", name="Про гру →").click()
    page.locator(".product-title svg.game-icon").wait_for()
    assert page.locator(".product-banner .icon-art, .product-details svg.game-icon").count() == 0
    assert page.locator(".product-banner-no-cover").count() == 1
    page.get_by_role("link", name="Увійти, щоб встановити").click()
    page.wait_for_url(origin+"/id/?game=blocks")
    assert not page.get_by_role("searchbox").count()
    for name,value in login.items():
        page.locator(f'input[name="{name}"]').fill(value)
    def click(label):
        page.get_by_role("button", name=label, exact=True).click()
    click("Увійти")
    page.wait_for_url(home+"#blocks")
    assert page.get_by_label("Консоль", exact=True).count() == 0
    page.get_by_role("link", name="Консолі", exact=True).click()
    click("Підтвердити")
    assert not page.get_by_role("searchbox").count()
    page.get_by_role("button", name="Скасувати").wait_for()
    assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
    task = send("sync", sync)["command"]
    assert task["game"] == "blocks"
    send("sync", sync | dict(job=task["id"], outcome="done", games={"blocks":1}))
    page.set_viewport_size({"width":1280,"height":800})
    page.goto(home)
    page.get_by_role("searchbox").fill("Blocks")
    click("Оновити")
    page.get_by_role("button", name="У черзі").wait_for()
    assert not page.get_by_role("dialog").count()
    page.get_by_role("link", name="Консолі", exact=True).click()
    click("Скасувати")
    page.once("dialog", lambda dialog: dialog.accept())
    page.locator(".game .arc-actions summary").click()
    click("Видалити")
    page.get_by_role("button", name="Скасувати").wait_for()
    assert send("sync", sync)["command"]["operation"] == "remove"

    second = dict(device=secrets.token_hex(32), slot=0)
    second["token"] = send("login", second | login)["token"]
    send("sync", second | dict(games={}, firmware="0.1.18", free=500000))
    owner_cookie = send("login", login)["cookie"]
    second_number = next(d["number"] for d in send("devices", {}, cookie=owner_cookie)["devices"]
                         if d["number"] != number)
    page.goto(home+"#blocks")
    click("Встановити")
    chooser = page.get_by_role("dialog", name="Виберіть консоль")
    chooser.wait_for()
    page.keyboard.press("Escape")
    chooser.wait_for(state="hidden")
    assert not send("sync", second | dict(games={}, firmware="0.1.18", free=500000))["command"]
    click("Встановити")
    chooser.get_by_role("button", name=f"Встановити · Arclet {second_number}", exact=True).click()
    page.get_by_role("status").filter(has_text=f"Додано до черги консолі «Arclet {second_number}».").wait_for()
    assert send("sync", second | dict(games={}, firmware="0.1.18", free=500000))["command"]["operation"] == "install"
    browser.close()
    print("ok   approval, search, direct update, cancellation, removal and console chooser")
