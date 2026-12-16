"""Optional Chromium smoke test using only a local test instance and disposable credentials."""
import os
import secrets
from playwright.sync_api import sync_playwright
from identity import PORT, send

with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv("CHROMIUM", "/usr/bin/chromium"))
    page = browser.new_page(viewport={"width": 360, "height": 740})
    page.set_default_timeout(30000)
    page.add_init_script("localStorage.setItem('arclet-language','uk')")
    page.goto(f"http://127.0.0.1:{PORT}/id/")

    def click(label):
        page.get_by_role("button", name=label, exact=True).click()

    def fill(name, value):
        page.locator(f'input[name="{name}"]').fill(value)

    nick = "UI_" + secrets.token_hex(5)
    password = secrets.token_hex(12)
    click("Створити Arclet ID")
    fill("nick", nick)
    fill("password", password)
    click("Створити Arclet ID")
    recovery = page.locator("code").inner_text()
    assert len(recovery) == 32
    assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
    click("Код збережено")
    page.reload()
    page.get_by_role("heading", name="Мої консолі").wait_for()
    page.get_by_label("Меню акаунта").click()
    page.locator(".arc-actions-popup", has_text="@" + nick).wait_for()
    page.keyboard.press("Escape")
    console = dict(device=secrets.token_hex(32), slot=2)
    start = send("start", console)
    click("Прив’язати консоль")
    fill("code", start["code"])
    click("Підтвердити код")
    page.get_by_text("Код підтверджено", exact=True).wait_for()
    click("Закрити")
    assert send("finish", console | dict(ticket=start["ticket"], nick=nick))["owner"]
    page.get_by_label("Меню акаунта").click()
    click("Вийти")
    click("Відновити обліковий запис")
    fill("nick", nick)
    fill("password", password + "1")
    fill("recovery", recovery)
    click("Відновити обліковий запис")
    assert page.locator("code").inner_text() != recovery
    click("Код збережено")
    page.get_by_label("Меню акаунта").click()
    click("Вийти")
    fill("nick", nick)
    fill("password", password + "1")
    click("Увійти")
    page.get_by_role("heading", name="Мої консолі").wait_for()
    page.get_by_label("Меню акаунта").click()
    page.locator(".arc-actions-popup", has_text="@" + nick).wait_for()
    page.keyboard.press("Escape")
    browser.close()
    print("ok   mobile registration, cookie, pairing, sign out, recovery, login")
