"""Browser smoke test for the account header against local API fixtures."""
import os
from pathlib import Path

from catalog_browser_fixture import use_legacy_catalog
from playwright.sync_api import expect, sync_playwright

root = Path(__file__).resolve().parents[1]
base = 'http://127.0.0.1:8787'
long = 'LongArcletUsername99'
mode = {'nick':long, 'avatar':'e'*144, 'signed_in':True}
probe = []
paths = ('/store/','/id/','/profile/','/social/','/id/account/','/developer/',
         '/developer/games/demo/','/developer/cli/','/developer/analytics/','/developer/review/','/developer/tester-invite/')

with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM', '/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page = browser.new_page(viewport=dict(width=1120,height=740),is_mobile=True,has_touch=True)
    page.set_default_timeout(6000)
    def route(r):
        url = r.request.url
        if url.split('?')[0] in tuple(base+p for p in paths):
            r.fulfill(path=root/'web/index.html')
        elif url in (base+'/id/app.js',base+'/id/app.css'):
            r.fulfill(path=root/'web/dist'/url.split('/')[-1])
        elif url=='https://ostapyrih.github.io/Arclet-Store/catalog.json':
            r.fulfill(headers={'access-control-allow-origin':'*'},json={'games':[dict(id='demo',name={'en':'Demo Game','uk':'Демо гра'})]})
        elif url.startswith(base+'/api/v1/id/'):
            op=url.split('/')[-1]
            probe.append(op)
            if op=='me':
                r.fulfill(status=200 if mode['signed_in'] else 401,json={
                    'nick':mode['nick'], 'avatar':mode['avatar']
                } if mode['signed_in'] else {})
            elif op=='developer': r.fulfill(json={'projects':[]})
            elif op=='devices': r.fulfill(json={'devices':[]})
            elif op=='logout':
                mode['signed_in']=False
                r.fulfill(json={})
            elif op in ('login','recover','register'):
                mode['signed_in']=True
                data={'nick':mode['nick']}
                if op=='login': data['avatar']=mode['avatar']
                else: data['recovery']='f'*32
                r.fulfill(json=data)
            elif op=='social':
                req=r.request.post_data_json
                if req['action']=='profile':
                    r.fulfill(json=dict(items=[dict(nick=mode['nick'],avatar=mode['avatar'],status='online',state='self')]))
                elif req['action']=='avatar':
                    mode['avatar']=req['text']
                    r.fulfill(json={})
                else: r.fulfill(json={})
            else: r.fulfill(json={})
        else: r.fulfill(status=404,body='')
    page.route('**/*',route)
    use_legacy_catalog(page)
    trigger=page.locator('.arc-header summary')
    popup=page.locator('.arc-header .arc-actions-popup')
    label=page.locator('.arc-account-nick')
    portrait=trigger.locator('canvas')
    page.goto(base+'/id/')
    expect(label).to_have_text('@'+long)
    expect(trigger).to_have_attribute('aria-label','Account menu · @'+long)
    expect(portrait).to_be_visible()
    page.wait_for_function("""() => document.querySelector('.arc-header canvas').getContext('2d').getImageData(0,0,1,1).data[3]===255""")
    assert portrait.evaluate("el=>el.width===12 && el.height===12")
    assert 'social' not in probe,probe
    trigger.focus()
    page.keyboard.press('Enter')
    expect(popup).to_be_visible()
    expect(popup.get_by_text('@'+long,exact=True)).to_have_count(0)
    for name in ('My profile','Developer Console'):
        expect(popup.get_by_role('link',name=name)).to_be_visible()
    expect(popup.get_by_role('button',name='English')).to_have_attribute('aria-pressed','true')
    page.keyboard.press('Escape')
    expect(popup).not_to_be_visible()
    expect(trigger).to_be_focused()
    if os.getenv('ARCLET_ACCOUNT_SCREENSHOTS'):
        trigger.click()
        page.screenshot(path='/tmp/arclet-account-desktop.png',full_page=False)
        page.keyboard.press('Escape')
    for locale in ('en','uk'):
        page.evaluate("locale=>localStorage.setItem('arclet-language',locale)",locale)
        for width in (320,360,390,430):
            page.set_viewport_size(dict(width=width,height=820))
            page.reload()
            expect(label).to_be_visible()
            expect(label).to_have_text('@'+long)
            trigger.click()
            assert popup.evaluate("""el=>{
              const w=document.documentElement.clientWidth, r=el.getBoundingClientRect()
              const nick=document.querySelector('.arc-account-nick'), t=el.parentElement.querySelector('summary').getBoundingClientRect()
              return r.left>=0 && r.right<=w && t.right<=w && nick.clientWidth>8 &&
                document.documentElement.scrollWidth<=w && !el.querySelector('.arc-dropdown')
            }"""),(locale,width)
            if locale=='uk' and width==360 and os.getenv('ARCLET_ACCOUNT_SCREENSHOTS'):
                page.screenshot(path='/tmp/arclet-account-mobile.png',full_page=False)
            page.keyboard.press('Escape')
    page.set_viewport_size(dict(width=360,height=820))
    trigger.click()
    english=popup.get_by_role('button',name='English')
    english.focus()
    page.keyboard.press('Enter')
    expect(page.locator('html')).to_have_attribute('lang','en')
    assert page.evaluate("localStorage.getItem('arclet-language')")=='en'
    page.reload()
    expect(page.locator('html')).to_have_attribute('lang','en')
    trigger.click()
    expect(popup.get_by_role('button',name='English')).to_have_attribute('aria-pressed','true')
    popup.get_by_role('link',name='My profile').click()
    expect(page).to_have_url(base+'/profile/')
    page.get_by_role('button',name='Edit profile').click()
    page.get_by_role('button',name='Avatar 2').click()
    page.wait_for_function("""() => document.querySelector('.arc-header canvas').getContext('2d').getImageData(0,0,1,1).data[0]===29""")
    assert mode['avatar']=='1'
    mode['avatar']='invalid'
    page.goto(base+'/id/')
    expect(portrait).to_have_count(0)
    expect(trigger.locator('.arc-initial')).to_have_text('L')
    trigger.click()
    popup.get_by_role('button',name='Sign out').click()
    expect(label).to_have_count(0)
    expect(page.get_by_role('heading',name='Sign in to Arclet ID')).to_be_visible()
    mode.update(nick='OtherAccount',avatar='0')
    page.get_by_role('button',name='Recover account').click()
    page.locator('input[name=nick]').fill('OtherAccount')
    page.locator('input[name=recovery]').fill('a'*32)
    page.locator('input[name=password]').fill('a'*20)
    page.get_by_role('button',name='Recover account',exact=True).click()
    expect(page.get_by_role('heading',name='Save your recovery code')).to_be_visible()
    trigger.click()
    expect(popup.get_by_role('button',name='Українська')).to_be_disabled()
    page.keyboard.press('Escape')
    page.get_by_role('button',name='I saved the code').click()
    expect(label).to_have_text('@OtherAccount')
    expect(trigger.locator('.arc-initial')).to_have_text('O')
    if os.getenv('ARCLET_ACCOUNT_SCREENSHOTS'):
        mode.update(nick='Ostap',avatar=''.join((
            '111111111111','111144441111','111444444111','114994499411',
            '114994499411','114444444411','114411114411','114444444411',
            '111444444111','111144441111','111111111111','111111111111',
        )))
        page.evaluate("localStorage.setItem('arclet-language','uk')")
        for width,name in ((360,'mobile'),(1120,'desktop')):
            page.set_viewport_size(dict(width=width,height=820))
            page.goto(base+'/id/')
            expect(label).to_have_text('@Ostap')
            trigger.click()
            page.mouse.move(0,0)
            page.screenshot(path=f'/tmp/arclet-account-{name}.png',full_page=False)
    for locale, name, suffix in (('en', 'For developers', ''), ('uk', 'Для розробників', 'uk/')):
        page.evaluate("locale=>localStorage.setItem('arclet-language',locale)",locale)
        for width in (320,1120):
            page.set_viewport_size(dict(width=width,height=820))
            docs_home='https://ostapyrih.github.io/Arclet-Docs/'+suffix
            for signed_in in (False,True):
                mode['signed_in']=signed_in
                for path in ('/store/','/store/#demo','/id/','/profile/','/social/','/id/account/',
                             '/developer/','/developer/games/demo/?view=builds','/developer/cli/?code=deadbeef',
                             '/developer/tester-invite/#'+'a'*64):
                    page.goto(base+path)
                    if path=='/store/#demo':
                        expect(page.get_by_role('heading',name='Demo Game' if locale=='en' else 'Демо гра')).to_be_visible()
                    if path not in ('/store/','/store/#demo'):
                        expect(page.get_by_text('Loading…',exact=True)).to_have_count(0)
                    footer=page.get_by_role('contentinfo')
                    expect(footer).to_have_count(1)
                    link=footer.get_by_role('link',name=name,exact=True)
                    expect(link).to_have_attribute('href',docs_home)
                    assert link.bounding_box()['height']>=44
                    expect(footer.get_by_role('link',name='Docs' if locale=='en' else 'Документація',exact=True)).to_have_attribute('href',docs_home+'start/')
                    expect(footer.get_by_role('link',name='GitHub')).to_have_attribute('href','https://github.com/ostapyrih/Arclet')
                    expect(footer.get_by_role('link',name='Project log' if locale=='en' else 'Щоденник проєкту')).to_have_attribute(
                        'href','https://hackaday.io/project/207746-arclet-an-open-source-gaming-platform-for-esp32')
                    expect(footer.get_by_role('link',name='Store' if locale=='en' else 'Магазин',exact=True)).to_have_attribute('href','/store/')
                    assert footer.get_by_role('link').evaluate_all("(links)=>links.every(a=>(a.origin===location.origin||a.rel==='noreferrer')&&!a.search&&!a.hash)")
                    assert page.evaluate('document.documentElement.scrollWidth <= document.documentElement.clientWidth')
                    expect(page.locator('.site-nav').get_by_role('link',name=name,exact=True)).to_have_count(0)
            for path, container in (('/developer/', '.projects-heading'),
                                    ('/developer/games/demo/', '.dev-release-header'),
                                    ('/developer/analytics/', '.analytics-overview'),
                                    ('/developer/review/', '.profile-heading')):
                page.goto(base+path)
                docs = page.locator(container).get_by_role('link', name='Docs' if locale=='en' else 'Документація', exact=True)
                expect(docs).to_have_count(1)
                expect(page.locator(container).locator('a.developer-docs-link')).to_be_visible()
                expect(docs).to_have_attribute('href', 'https://ostapyrih.github.io/Arclet-Docs/'+suffix)
                assert docs.bounding_box()['height'] >= 44
                assert page.evaluate('document.documentElement.scrollWidth <= document.documentElement.clientWidth')
    browser.close()

print('ok   avatar in header and profile update, fallback/sign-out/recovery, keyboard and persistent language, 320–430 and desktop, localized Store footer and Developer Console docs')
