"""Browser Testers and sign-in-aware invite entry point with private API fixtures."""
import os
from datetime import datetime, timedelta, timezone
from pathlib import Path
from urllib.parse import urlparse
from catalog_browser_fixture import use_legacy_catalog
from playwright.sync_api import expect, sync_playwright

root = Path(__file__).resolve().parents[1]
base = 'http://127.0.0.1:8787'
access='/developer/games/microcity/?view=access'
builds='/developer/games/microcity/?view=builds'
landing='/developer/tester-invite/'
token='1a'*32
first='1'*128
second='2'*128
fixed=datetime(2026, 12, 16, 20, tzinfo=timezone.utc)
expiry=(fixed+timedelta(days=28)).isoformat()
past=(fixed-timedelta(days=1)).isoformat()
# A deliberately near deadline exercises the UI as an open tab crosses expiry.
near=(fixed+timedelta(seconds=30)).isoformat()
old='3'*128
no_sig='4'*128
public='5'*128
mode=dict(user='Owner', joined=False, full=False, fail=False, link_cap=False)
members=['DPadFox','mono_lab']
invites=[dict(id=8)]
shared={old}
writes, errors=[], []


def route(r):
    url=r.request.url
    path=urlparse(url).path
    assert token not in url, 'Invite token must not be sent in a request URL'
    if path.startswith('/developer/'):
        return r.fulfill(path=root/'web/index.html')
    if path in ('/id/app.js','/id/app.css'):
        return r.fulfill(path=root/'web/dist'/path.rsplit('/',1)[1])
    if path=='/api/v1/id/me':
        return r.fulfill(status=200 if mode['user'] else 401,json={'nick':mode['user']})
    if path=='/api/v1/id/login':
        mode['user']='Recipient'
        return r.fulfill(json={'nick':mode['user']})
    if path=='/api/v1/id/developer':
        args=r.request.post_data_json
        action=args['action']
        owned=mode['user']=='Owner'
        entry=dict(game='microcity',title='MicroCity',description='',owned=owned)
        if action=='list':
            return r.fulfill(json=dict(developer=[entry] if owned or mode['joined'] else []))
        if action=='get':
            data=dict(entry,assets={},builds=[
                dict(sha512=sha,version=ver,bytes=1000,policy=0,architectures='ESP32',published=sha==public,
                     test_shared=sha in shared, test_expires_at=deadline,test_expired=sha==old)
                for sha,ver,deadline in [(second,0x010104,expiry),(first,0x010103,near),
                    (old,0x010102,past),(no_sig,0x010101,None),(public,0x010000,past)]],submissions=[],testers=members if owned else [],
                listing_revision=0,listing_review_allowed=False,listing_has_changes=False)
            if owned:
                data['test_group']=dict(limit=32, used=32 if mode['full'] else len(members),
                                       members=32 if mode['full'] else len(members),invites=invites)
            return r.fulfill(json=dict(developer=data))
        writes.append(args)
        if mode['fail']:
            return r.fulfill(status=409,json={'error':'test group has no free seats'})
        if mode['link_cap'] and action=='createInvite':
            return r.fulfill(status=409,json={'error':'too many active invite links'})
        if action=='invite':
            members.append(args['text'])
        if action=='uninvite':
            members.remove(args['text'])
        if action=='createInvite':
            entry=dict(id=9)
            invites.append(entry)
            return r.fulfill(json=dict(developer=dict(entry,token=token)))
        if action=='revokeInvite':
            invites[:]=[i for i in invites if i['id']!=args['job']]
        if action=='publishTestBuild':
            shared.add(args['code'])
        if action=='acceptInvite':
            assert args==dict(action='acceptInvite',code=token)
            mode['joined']=True
            return r.fulfill(json=dict(developer={'game':'microcity'}))
        return r.fulfill(json={})
    if url=='https://ostapyrih.github.io/Arclet-Store/catalog.json':
        return r.fulfill(json=dict(games=[]),headers={'access-control-allow-origin':'*'})
    return r.fulfill(status=404,body='')


with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page=browser.new_page(viewport=dict(width=1280,height=900),has_touch=True,is_mobile=True)
    page.clock.install(time=fixed)
    page.set_default_timeout(6000)
    page.on('pageerror',lambda error:errors.append(str(error)))
    page.route('**/*',route)
    use_legacy_catalog(page)
    page.add_init_script("""Object.defineProperty(navigator,'clipboard',{value:{
        async writeText(value){window.copiedInvite=value}
      }});""")
    page.goto(base+access)
    expect(page.get_by_role('heading',name='Test group')).to_be_visible()
    expect(page.get_by_text('2 of 32')).to_be_visible()
    expect(page.get_by_text('No expiry')).to_be_visible()
    expect(page.get_by_role('button',name='Copy invitation #8')).to_have_count(0)
    page.get_by_label('By Arclet ID username').fill('@PixelMira')
    page.get_by_role('button',name='Add',exact=True).click()
    expect(page.get_by_text('@PixelMira',exact=True)).to_be_visible()
    expect(page.get_by_text('3 of 32')).to_be_visible()
    assert writes[-1]==dict(action='invite',game='microcity',text='PixelMira')
    page.get_by_role('button',name='Create link').click()
    dialog=page.get_by_role('dialog')
    expect(dialog).to_be_visible()
    expect(dialog.get_by_role('textbox')).to_have_value(base+landing+'#'+token)
    dialog.get_by_role('button',name='Copy',exact=True).click()
    assert page.evaluate('window.copiedInvite')==base+landing+'#'+token
    dialog.get_by_role('button',name='Close').press('Enter')
    expect(dialog).not_to_be_visible()
    expect(page.get_by_role('button',name='Create link')).to_be_focused()
    expect(page.get_by_text('3 of 32')).to_be_visible()
    assert page.evaluate('Object.values(localStorage).concat(Object.values(sessionStorage)).every(x=>!x.includes("'+token+'"))')
    page.reload()
    expect(page.get_by_role('button',name='Copy invitation #9')).to_have_count(0)
    remove_link=page.get_by_role('button',name='Revoke invitation #9')
    remove_link.click()
    dialog.get_by_role('button',name='Revoke',exact=True).click()
    expect(remove_link).to_have_count(0)
    assert writes[-1]==dict(action='revokeInvite',game='microcity',job=9)
    page.get_by_role('button',name='Revoke access for @PixelMira').click()
    dialog.get_by_role('button',name='Revoke',exact=True).click()
    expect(page.get_by_text('@PixelMira',exact=True)).to_have_count(0)
    send=page.get_by_role('button',name='Send to group')
    send.click()
    expect(dialog.get_by_role('heading',name='Send a build to the test group')).to_be_visible()
    page.keyboard.press('Escape')
    expect(dialog).not_to_be_visible()
    assert shared=={old}
    send.click()
    dialog.get_by_role('combobox',name='Build').click()
    expect(page.get_by_role('option')).to_have_count(2)
    page.get_by_role('option',name='v1.1.3 · Not shared').click()
    expect(dialog.locator('time')).to_have_attribute('datetime',near)
    expect(dialog.locator('time')).to_contain_text('UTC')
    dialog.get_by_role('button',name='Send to group').click()
    expect(page.get_by_text('Available to the group',exact=True)).to_be_visible()
    assert writes[-1]==dict(action='publishTestBuild',game='microcity',code=first)
    mode.update(full=True)
    page.reload()
    expect(page.get_by_text('32 of 32')).to_be_visible()
    expect(page.get_by_role('button',name='Create link')).to_be_enabled()
    expect(page.get_by_role('button',name='Add',exact=True)).to_be_disabled()
    mode.update(link_cap=True)
    page.get_by_role('button',name='Create link').click()
    expect(page.get_by_role('alert')).to_contain_text('Too many active links')
    mode.update(link_cap=False)
    for locale in ('en','uk'):
        page.evaluate("locale=>localStorage.setItem('arclet-language',locale)",locale)
        page.reload()
        expect(page.locator('.test-group')).to_be_visible()
        for width in (320,390,1280):
            page.set_viewport_size(dict(width=width,height=920))
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'),(locale,width)
            if locale=='uk' and width in (390,1280) and os.getenv('TEST_GROUP_SCREENSHOTS'):
                page.screenshot(path=f'/tmp/arclet-test-group-built-{width}.png',full_page=True)

    # A Store release may have historical metadata, but never uses test expiry UI.
    page.evaluate("localStorage.setItem('arclet-language','en')")
    page.goto(base+builds)
    public_row=page.locator('#build-'+public)
    public_row.locator('summary').click()
    expect(public_row.locator('.test-build-expiry')).to_have_count(0)
    expect(public_row.get_by_role('link',name='Download')).to_be_visible()
    unsigned=page.locator('#build-'+no_sig)
    unsigned.locator('summary').click()
    expect(unsigned.get_by_text('Test signature unavailable',exact=False)).to_be_visible()
    expect(unsigned.locator('.dev-test')).to_have_count(0)
    expect(unsigned.get_by_role('link',name='Download')).to_be_visible()

    # Clicking the link is not acceptance, including when it leads through login.
    page.evaluate("localStorage.setItem('arclet-language','en')")
    mode.update(user=None)
    page.goto(base+landing+'#'+token)
    expect(page.get_by_role('heading',name='Sign in to Arclet ID')).to_be_visible()
    expect(page).to_have_url(base+landing)
    assert not [w for w in writes if w['action']=='acceptInvite']
    page.locator('[name=nick]').fill('Recipient')
    page.locator('[name=password]').fill('test-password-123')
    page.locator('form').get_by_role('button').click()
    expect(page.get_by_role('heading',name='Test group invitation')).to_be_visible()
    expect(page.get_by_text('Join as @Recipient',exact=False)).to_be_visible()
    assert not [w for w in writes if w['action']=='acceptInvite']
    mode.update(fail=True)
    page.get_by_role('button',name='Accept invitation').click()
    expect(page.get_by_role('alert')).to_contain_text('The test group is full')
    assert not mode['joined']
    mode.update(fail=False)
    page.get_by_role('button',name='Accept invitation').click()
    page.get_by_role('link',name='Open test builds').click()
    expect(page).to_have_url(base+builds)
    expect(page.get_by_role('heading',name='Shared test builds')).to_be_visible()
    expect(page.locator('.release-build')).to_have_count(2)
    live=page.locator('#build-'+first)
    expired=page.locator('#build-'+old)
    expect(live).to_contain_text('v1.1.3')
    expired.locator('summary').click()
    expect(expired.get_by_text('Test signature expired')).to_be_visible()
    expect(expired.locator('time')).to_have_attribute('datetime',past)
    expect(expired.get_by_role('link',name='Download')).to_have_count(0)
    live.locator('summary.release-build-row').click()
    expect(live.get_by_role('link',name='Download')).to_be_visible()
    page.clock.fast_forward(31_000)
    expect(live.get_by_text('Test signature expired')).to_be_visible()
    expect(live.get_by_role('link',name='Download')).to_have_count(0)
    expect(page.get_by_role('link',name='Testers',exact=True)).to_have_count(0)
    expect(page.locator('#build-'+second)).to_have_count(0)
    assert not errors,errors
    browser.close()
    print('ok  Testers: member cap, reusable links without expiry, fixed expiry metadata, explicit sharing, by nick, one-time disclosure, revoke, auth and explicit accept, EN/UK mobile & desktop')
