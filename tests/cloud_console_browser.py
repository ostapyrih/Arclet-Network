"""Opt-in loopback UI against the actual Dev fixture. Never call a remote endpoint."""
import os
import re
import sys
from pathlib import Path
from playwright.sync_api import expect, sync_playwright
from catalog_browser_fixture import use_v1_catalog

base,game=sys.argv[1:]
assert re.fullmatch(r'https://127\.0\.0\.1:[0-9]+',base)
assert re.fullmatch(r'[a-z0-9_-]+',game)
owner=sys.stdin.read()
assert re.fullmatch(r'[a-f0-9]{64}',owner)
url=base+'/developer/games/'+game+'/?view=services#cloud-data'
with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),args=['--no-sandbox'])
    ctx=browser.new_context(ignore_https_errors=True)
    ctx.add_cookies([dict(name='__Host-arclet',value=owner,url=base+'/',httpOnly=True,secure=True,sameSite='Strict')])
    p=ctx.new_page()
    p.set_default_timeout(6500)
    p.route('**/*',lambda route:route.continue_() if route.request.url.startswith(base+'/') else route.abort())
    use_v1_catalog(p)
    errors=[]
    p.on('pageerror',lambda e: errors.append(str(e)))
    p.goto(url)
    root=p.locator('.cd-root')
    expect(root.locator('.cd-collection')).to_contain_text('inventory')
    expect(root.locator('.cd-collection')).to_contain_text('1 / 64 documents')
    p.get_by_role('link',name='Cloud Storage',exact=True).click()
    expect(root).to_contain_text('Cloud Storage is unavailable on this deployment.')
    p.get_by_role('link',name='Cloud Database',exact=True).click()
    toggle=root.get_by_role('switch')
    expect(toggle).to_be_checked()
    toggle.click()
    expect(toggle).not_to_be_checked()
    toggle.click()
    expect(toggle).to_be_checked()
    for locale in ('en','uk'):
        p.evaluate("lang=>localStorage.setItem('arclet-language',lang)",locale)
        p.reload()
        expect(toggle).to_be_checked()
        root.locator('summary').click()
        expect(root.locator('code')).to_contain_text('Content-Length: 9')
        for width in (320,390,1280):
            p.set_viewport_size(dict(width=width,height=920))
            assert p.evaluate("document.documentElement.scrollWidth <= innerWidth"),(width,locale)
            if os.getenv('ARCLET_SCREENSHOTS'):
                p.locator('.services').screenshot(path=Path(os.environ['ARCLET_SCREENSHOTS'])/f'cloud-data-{locale}-{width}.png')
    form=root.locator('form')
    field=form.locator('input')
    field.fill('bad / name')
    expect(form.locator('button')).to_be_disabled()
    field.fill('inventory')
    form.locator('button').click()
    expect(root.get_by_role('alert')).to_contain_text('вже є')
    field.fill('player_loadout')
    form.locator('button').click()
    expect(root.locator('.cd-collection')).to_have_count(2)
    p.reload()
    expect(root.locator('.cd-collection')).to_have_count(2)
    assert not errors,errors
    browser.close()
    print('Real Dev UI: EN/UK 320, 390, 1280, usage, conflict, create/reload, build off/on and unavailable Files passed.')
