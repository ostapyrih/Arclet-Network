"""Chromium Store and homepage bundles on localhost, with offline v1 and legacy fixtures."""
import base64
import os
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

from catalog_browser_fixture import proxy_path, proxy_headers, base as store, v1_documents
from playwright.sync_api import expect, sync_playwright

base = 'http://127.0.0.1:8787'
web = Path(__file__).resolve().parents[1] / 'web'
revision = '1'*64
prefix = f'v1/{revision}'
index = 'v1/index.json'
detail = prefix+'/games/orbit.json'
hero = prefix+'/games/lab0.json'
temporary = {'mode':'v1', 'signed_in':True}
catalog_reads, commands, errors = [], [], []
icon = base64.b64encode(bytes([0xE0])*256).decode()
game = dict(id='orbit', name=dict(en='Orbit', uk='Орбіта'), version='1.2.3', genre='simulation',
            description=dict(en='A much longer description for the complete public game listing.',
                             uk='Довший опис для повної сторінки опублікованої гри.'),
            author='Demo Developer', publisher='Demo Publisher', size=2048, min_system='0.1.40',
            cover=store+'media/orbit.png', icon_base64=icon,
            screenshots=[store+'media/screen.png'], source_url='https://example.com/src', license='MIT')
labs = [dict(id=f'lab{i}', version='0.1.0', name=dict(en=f'Lab {i}', uk=f'Лабораторія {i}'),
             description=dict(en=f'Featured lab {i}: This is the full description')) for i in range(8)]
catalog = dict(games=labs+[game])
docs = v1_documents(catalog, revision)
device = dict(number=7, name='Desk', owner=True, online=True, firmware='0.1.42', games={'orbit':0x010202},
              screen='mono', free=102400, queue=[])


def serve(route):
    url = route.request.url
    if proxy_path(url) or url.startswith(store):
        path = proxy_path(url) or url.removeprefix(store)
        if path.startswith('media/'):
            return route.fulfill(content_type='image/svg+xml', body='<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32"/>')
        catalog_reads.append(path)
        headers = proxy_headers
        mode = temporary['mode']
        assert path in docs, path
        if mode=='missing' and path==index:
            return route.fulfill(status=404, headers=headers)
        if (mode=='badpage' and path.endswith('/pages/2.json')) or (mode=='baddetail' and path==detail):
            return route.fulfill(json=dict(docs[path],revision='2'*64), headers=headers)
        return route.fulfill(json=docs[path], headers=headers)
    if not url.startswith(base+'/'):
        return route.abort()
    loc = urlsplit(url)
    if loc.path=='/':
        lang = parse_qs(loc.query).get('lang',['en'])[0]
        return route.fulfill(path=web/'dist'/'home'/f'{lang}.html')
    if loc.path in ('/store/','/id/'):
        return route.fulfill(path=web/'index.html')
    if loc.path.startswith('/id/'):
        file = web/'dist'/loc.path.removeprefix('/id/')
        if file.is_file():
            return route.fulfill(path=file)
    if loc.path=='/api/v1/id/me':
        return route.fulfill(status=200 if temporary['signed_in'] else 401,json={'nick':'Example'} if temporary['signed_in'] else {})
    if loc.path=='/api/v1/id/devices':
        return route.fulfill(json={'devices':[device]})
    if loc.path=='/api/v1/id/enqueue':
        commands.append(route.request.post_data_json)
        return route.fulfill(json={'next':1})
    return route.fulfill(status=404)


with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'), args=['--no-sandbox'])
    p = None
    for locale, name, update, try_again in [
        ('en','Orbit','Update','Try again'),
        ('uk','Орбіта','Оновити','Спробувати знову'),
    ]:
        for width in (320,1280):
            # A prior document can still have an in-flight detail request.
            # Isolate cases so its request can't count against the new home.
            if p is not None:
                p.close()
            p = browser.new_page(viewport=dict(width=width,height=920))
            p.set_default_timeout(6000)
            p.route('**/*', serve)
            p.on('pageerror', lambda e: errors.append(str(e)))
            catalog_reads.clear()
            p.goto(base+'/?lang='+locale)
            expect(p.locator('#headline')).to_be_visible()
            for anchor in ('boards','developers','about','content'):
                p.evaluate('anchor=>location.hash=anchor',anchor)
                expect(p).to_have_url(base+'/?lang='+locale+'#'+anchor)
            assert not catalog_reads, catalog_reads
            p.goto(base+'/store/')
            expect(p.locator('.shelf article')).to_have_count(9)
            # Other cards are summaries; on the shelf only the featured row
            # fetches a complete listing, to preserve its full description.
            expect(p.locator('.banner p')).to_have_text(labs[0]['description']['en'])
            assert sorted(catalog_reads)==sorted([index,hero,prefix+'/pages/1.json',prefix+'/pages/2.json']),catalog_reads
            # The second page carries the selected game. Search and category
            # filter must include later pages before opening the full listing.
            p.get_by_role('searchbox').fill(name)
            expect(p.locator('.shelf article')).to_have_count(1)
            p.get_by_role('searchbox').fill('')
            p.get_by_role('combobox').click()
            p.get_by_role('option',name='Simulation' if locale=='en' else 'Симулятор',exact=True).click()
            expect(p.locator('.shelf article')).to_have_count(1)
            catalog_reads.clear()
            p.locator('.shelf a[href="#orbit"]').click()
            expect(p.locator('.product-title h1')).to_have_text(name)
            expect(p.locator('.product-banner p')).to_have_text(game['description'][locale])
            expect(p.locator('.product-title svg.game-icon')).to_be_visible()
            expect(p.locator('.screenshot-gallery a')).to_have_count(1)
            expect(p.locator('.product-details a[href="https://example.com/src"]')).to_be_visible()
            expect(p.locator('.product-details')).to_contain_text('0.1.40')
            assert catalog_reads==[detail],catalog_reads
            assert p.evaluate('document.documentElement.scrollWidth <= innerWidth'),(locale,width)
            if width==320:
                p.get_by_role('button',name=update,exact=True).click()
                expect(p.locator('.product-banner [role=status]')).to_be_visible()
                assert commands[-1]==dict(console=7,operation='update',game='orbit',catalog_revision=revision,version=0x010203)
            p.goto(base+'/?lang='+locale+'#%6frbit')
            expect(p).to_have_url(base+'/store/#orbit')
            expect(p.locator('.product-title h1')).to_have_text(name)
        temporary['mode']='baddetail'
        p.reload()
        expect(p.get_by_role('alert')).to_be_visible()
        assert all(path in docs for path in catalog_reads)
        temporary['mode']='v1'
        p.get_by_role('button',name=try_again).click()
        expect(p.locator('.product-title h1')).to_have_text(name)
        temporary['signed_in']=False
        p.reload()
        expect(p.get_by_role('link',name='Sign in to install' if locale=='en' else 'Увійти, щоб встановити')).to_have_attribute('href','/id/?game=orbit')
        temporary['signed_in']=True
    temporary['mode']='badpage'
    catalog_reads.clear()
    p.goto(base+'/store/')
    expect(p.get_by_role('alert')).to_be_visible()
    expect(p.locator('.shelf article')).to_have_count(0)
    assert all(path in docs for path in catalog_reads)
    temporary['mode']='missing'
    catalog_reads.clear()
    p.reload()
    expect(p.get_by_role('alert')).to_be_visible()
    expect(p.locator('.shelf article')).to_have_count(0)
    assert set(catalog_reads)=={index}, catalog_reads
    catalog_reads.clear()
    p.goto(base+'/?lang=en#orbit')
    expect(p.locator('#legacy-link')).to_be_visible()
    assert p.url==base+'/?lang=en#orbit'
    assert set(catalog_reads)=={index}, catalog_reads
    temporary['mode']='v1'
    p.locator('#retry-legacy').click()
    expect(p).to_have_url(base+'/store/#orbit')
    expect(p.locator('.product-title h1')).to_have_text('Orbit')
    assert not errors, errors
    browser.close()
    print('ok  v1 catalog: two pages, one game detail, compatibility and install update, en/uk 320/1280, home/deep links, mixed revision and missing-index error')
