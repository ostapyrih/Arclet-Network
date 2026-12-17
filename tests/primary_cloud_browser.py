"""Real primary-realm owner controls using only the isolated TLS/SQL fixture."""
import os
import re
import sys
from pathlib import Path
from playwright.sync_api import expect, sync_playwright
from catalog_browser_fixture import use_v1_catalog

base,game=sys.argv[1:]
assert re.fullmatch(r"https://127\.0\.0\.1:[0-9]+",base) and re.fullmatch("[a-z0-9_-]+",game)
owner=sys.stdin.read()
assert re.fullmatch(r"[a-f0-9]{64}",owner)
with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv("CHROMIUM","/usr/bin/chromium"),args=['--no-sandbox'])
    ctx=browser.new_context(ignore_https_errors=True)
    ctx.add_cookies([dict(name='__Host-arclet',value=owner,url=base+'/',httpOnly=True,secure=True,sameSite='Strict')])
    p=ctx.new_page()
    p.set_default_timeout(6500)
    p.route('**/*',lambda route:route.continue_() if route.request.url.startswith(base+'/') else route.abort())
    use_v1_catalog(p)
    errors=[]
    p.on('pageerror',lambda e: errors.append(str(e)))
    url=base+'/developer/games/'+game+'/?view=services#cloud-data'
    p.goto(url)
    root=p.locator('.cd-root')
    expect(root.locator('.cd-collection').first).to_contain_text('8 / 64 documents')
    expect(root.get_by_role('button',name='Testers',exact=True)).to_have_attribute('aria-pressed','true')
    root.get_by_role('button',name='Development',exact=True).click()
    expect(root.locator('.cd-collection')).to_contain_text('0 / 64 documents')
    expect(root.get_by_role('switch', name="Database access for Development")).to_be_checked()
    root.get_by_role('button',name='Testers',exact=True).click()
    expect(root.locator('.cd-collection').first).to_contain_text('8 / 64 documents')
    field=root.get_by_label("New private collection")
    field.fill('browser-loadout')
    root.get_by_role('button',name='Create',exact=True).click()
    expect(root.locator('.cd-collection').first).to_contain_text('browser-loadout')
    editor=root.locator('.cd-rules').first
    editor.locator('summary').click()
    editor.get_by_role('textbox').fill('{"version":1,"read":"signedIn","create":"isServer"}')
    editor.get_by_role('checkbox').check()
    editor.get_by_role('button',name='Validate',exact=True).click()
    expect(root.get_by_role('status').filter(has_text='No changes were saved')).to_be_visible()
    editor.get_by_role('button',name='Apply to Testers',exact=True).click()
    expect(root.get_by_role('status').filter(has_text='Rules applied')).to_be_visible()
    editor.locator('summary').click()
    expect(editor.get_by_role('checkbox')).to_be_checked()
    expect(editor.get_by_role('textbox')).to_have_value(re.compile('isServer'))
    field.fill('inventory')
    root.get_by_role('button',name='Create',exact=True).click()
    expect(root.get_by_role('alert')).to_contain_text('already exists')
    root.get_by_role('button',name='Store',exact=True).click()
    expect(root.locator('.cd-collection')).to_have_count(1)
    expect(root.locator('.cd-collection')).to_contain_text('0 / 64 documents')
    switch=root.get_by_role('switch', name="Database access for Store")
    expect(switch).to_be_checked()
    switch.click()
    expect(switch).not_to_be_checked()
    expect(root.get_by_role('status')).to_contain_text('Existing data was kept')
    switch.click()
    expect(switch).to_be_checked()
    for locale in ('en','uk'):
        p.evaluate("lang=>localStorage.setItem('arclet-language',lang)",locale)
        p.reload()
        expect(root.locator('.cd-collection')).to_have_count(3)
        for width in (320,390,1280):
            p.set_viewport_size(dict(width=width,height=920))
            assert p.evaluate("document.documentElement.scrollWidth <= innerWidth"),(width,locale)
            if os.getenv('ARCLET_SCREENSHOTS'):
                p.locator('.services').screenshot(path=Path(os.environ['ARCLET_SCREENSHOTS'])/f'cloud-data-primary-{locale}-{width}.png')
        expect(root.locator('.cd-files')).to_contain_text('Unavailable' if locale=='en' else 'Недоступно')
    assert not errors,errors
    browser.close()
    print('Real primary owner UI: Development/Testers/Store separation, create/conflict, quota meters, toggle, English/Ukrainian 320/390/1280 and unavailable Files passed.')
