"""CLI access moves to Account settings without breaking terminal-issued links."""
import os
from pathlib import Path
from catalog_browser_fixture import use_legacy_catalog
from playwright.sync_api import expect, sync_playwright

base='http://127.0.0.1:8787'
project=base+'/developer/games/ardubreakout/'
web=Path(__file__).resolve().parents[1]/'web'
login=False
tokens=[]
ops=[]
errors=[]
payload=dict(game='ardubreakout', title='ArduBreakout', owned=True)
def route(r):
    global login,tokens
    u=r.request.url
    if u.startswith(base+'/developer/') or u.split('?')[0] in (base+'/id/account/',base+'/profile/'):
        return r.fulfill(path=web/'index.html')
    if u in (base+'/id/app.js',base+'/id/app.css'):
        return r.fulfill(path=web/'dist'/u.split('/')[-1])
    if u.endswith('/id/me'):
        return r.fulfill(status=200 if login else 401,json={'nick':'Example'} if login else {})
    if u.endswith('/id/login'):
        login=True
        return r.fulfill(json={'nick':'Example'})
    if u.endswith('/id/account-settings'):
        return r.fulfill(json={'nick':'Example','display_name':'','email':''})
    if u.endswith('/id/developer'):
        body=r.request.post_data_json
        action=body['action']
        ops.append(body)
        if action=='get':
            data=dict(payload,assets={},builds=[],submissions=[],testers=[],listing_review_allowed=False,listing_has_changes=False)
        elif action=='list': data=[payload]
        elif action=='cliApprove':
            assert body==dict(action='cliApprove',code='c0ffee24')
            tokens=[dict(id=4,created_at='2026-12-16T17:00:00Z',expires='2027-01-15T17:00:00Z')]
            data={}
        elif action=='cliRevoke':
            assert body==dict(action='cliRevoke',job=4)
            tokens=[]
            data={}
        elif action=='cliTokens': data=tokens
        else: raise AssertionError(action)
        return r.fulfill(json=dict(developer=data,reviewer=True))
    if u.endswith('catalog.json'):
        return r.fulfill(headers={'access-control-allow-origin':'*'},json={'games':[]})
    r.fulfill(status=404,body='')

with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),args=['--no-sandbox'])
    p=browser.new_page(viewport=dict(width=390,height=900),permissions=['clipboard-read','clipboard-write'])
    p.route('**/*',route)
    use_legacy_catalog(p)
    p.on('pageerror',lambda e: errors.append(str(e)))
    signin=base+'/developer/cli/?code=c0ffee24'
    p.goto(signin)
    expect(p.get_by_text('Sign in to Arclet ID to authorize the CLI.')).to_be_visible()
    p.locator('input[name=nick]').fill('Example')
    p.locator('input[name=password]').fill('ExamplePassword')
    p.get_by_role('button',name='Sign in',exact=True).click()
    expect(p).to_have_url(signin)
    assert not any(e['action']=='cliApprove' for e in ops)
    code=p.get_by_role('textbox',name='Code from your terminal')
    expect(code).to_have_value('') # Never accept a code from a shared URL.
    code.fill('c0ffee24')
    p.get_by_role('button',name='Confirm sign-in').click()
    expect(p.get_by_text('Sign-in confirmed. Return to your terminal.')).to_be_visible()
    p.goto(base+'/developer/')
    expect(p.get_by_role('navigation',name='Developer Console').get_by_role('link')).to_have_count(3)
    p.get_by_label('Account menu · @Example').click()
    p.get_by_role('link',name='Account settings',exact=True).click()
    expect(p).to_have_url(base+'/id/account/')
    p.get_by_role('navigation',name='Account settings').get_by_role('link',name='CLI access').click()
    expect(p).to_have_url(base+'/id/account/?tab=cli')
    expect(p.get_by_text('CLI session #4',exact=True)).to_be_visible()
    expect(p.get_by_role('heading',name='Account settings')).to_be_visible()
    expect(p.get_by_role('heading',name='CLI sign-in')).to_have_count(0)
    expect(p.get_by_role('link',name='Enter terminal code')).to_have_attribute('href','/developer/cli/')
    p.get_by_role('button',name='Revoke',exact=True).click()
    expect(p.get_by_text('No active sessions.')).to_be_visible()
    p.goto(base+'/developer/cli/')
    expect(p.get_by_role('heading',name='CLI sign-in')).to_be_visible()
    expect(p.get_by_role('textbox',name='Code from your terminal')).to_have_value('')
    for locale, cli, upload, copy, settings, docs in [
        ('en','Upload via CLI','↑ Upload build','Copy commands','Account settings','https://ostapyrih.github.io/Arclet-Docs/cli-ship/'),
        ('uk','Завантажити через CLI','↑ Завантажити збірку','Копіювати команди','Налаштування акаунта','https://ostapyrih.github.io/Arclet-Docs/uk/cli-ship/')]:
        p.evaluate("lang=>localStorage.setItem('arclet-language',lang)",locale)
        for width in (320,390,1280):
            p.set_viewport_size(dict(width=width,height=920))
            p.goto(project+'?view=builds')
            toggle=p.get_by_role('button',name=cli,exact=True)
            expect(toggle).to_have_attribute('aria-expanded','false')
            nav=p.locator('.dev-release-header nav')
            expect(nav.get_by_role('link')).to_have_count(6)
            assert nav.evaluate("(el)=>[...el.children].every(a=>a.offsetWidth && a.getBoundingClientRect().right<=el.getBoundingClientRect().right+1)")
            assert p.evaluate("""() => {
              const r=s=>document.querySelector(s).getBoundingClientRect(), c=b=>b.top+b.height/2;
              return Math.abs(c(r('.dev-release-header h1'))-c(r('.dev-game-icon')))<1&&
              Math.abs(r('.developer-workspace-links').left-r('.dev-release-header').left)<1;
            }""")
            with p.expect_file_chooser() as hit:
                p.get_by_role('button',name=upload,exact=True).click()
            assert hit.value.element.get_attribute('accept')=='.arc'
            toggle.focus()
            p.keyboard.press('Enter')
            expect(toggle).to_have_attribute('aria-expanded','true')
            expect(p.locator('.cli-build-disclosure a')).to_have_attribute('href',docs)
            p.get_by_role('button',name=copy,exact=True).click()
            assert p.evaluate('navigator.clipboard.readText()')==f'arclet login --network "{base}"\narclet upload build/ardubreakout.arc --network "{base}"'
            assert p.evaluate('document.documentElement.scrollWidth <= innerWidth'),(locale,width)
            if os.getenv('ARCLET_CLI_SCREENSHOTS') and width in (390,1280):
                p.screenshot(path=f'/tmp/arclet-cli-builds-{locale}-{width}.png',full_page=True)
            p.goto(base+'/id/account/')
            expect(p.get_by_role('heading',name=settings)).to_be_visible()
            assert p.evaluate('document.documentElement.scrollWidth <= innerWidth'),(locale,width)
    assert not errors,errors
    browser.close()
print('CLI issued-code link, settings and revocation, actual upload picker and clipboard, EN/UK and 320/390/1280 verified')
