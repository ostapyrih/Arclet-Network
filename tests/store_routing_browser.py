"""Live local Arclet Network router and frontend; the public catalog is an offline fixture."""
import os
import re
from urllib.parse import urlparse

from catalog_browser_fixture import base as store_base, v1_documents
from playwright.sync_api import expect, sync_playwright

base = 'http://127.0.0.1:' + os.getenv('API_PORT', '8787')
catalog = dict(games=[
    dict(id='microcity', name={'en': 'MicroCity', 'uk': 'МікроМісто'}, genre='simulation', size=1024, version='1.0.0'),
    # A same-name published game at /store/#boards must not steal the landing anchor.
    dict(id='boards', name={'en': 'Boards game', 'uk': 'Гра Плати'}, size=1024, version='1.0.0'),
    dict(id='about', name={'en': 'About game'}, size=1024, version='1.0.0'),
    dict(id='content', name={'en': 'Content game'}, size=1024, version='1.0.0'),
])

catalog_docs = v1_documents(catalog)

with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM', '/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page=browser.new_page(viewport=dict(width=390,height=900))
    page.set_default_timeout(7000)
    errors, requests, local_requests = [], [], []
    page.on('pageerror', lambda error: errors.append(str(error)))
    def route(r):
        path=r.request.url.removeprefix(store_base)
        if path in catalog_docs:
            requests.append(path)
            return r.fulfill(json=catalog_docs[path],headers={'Access-Control-Allow-Origin':'*'})
        if r.request.url.startswith(base+'/'):
            local_requests.append(urlparse(r.request.url).path)
            return r.continue_()
        return r.abort()
    page.route('**/*',route)
    def assert_landing(url):
        page.goto(base+url)
        expect(page.locator('#headline')).to_be_visible()
        assert page.url==base+url,page.url
        assert page.locator('.shop').count()==0
    assert_landing('/')
    assert 'An open-source ecosystem' in page.locator('.intro').inner_text()
    assert '/id/app.js' not in local_requests and '/api/v1/id/me' not in local_requests
    assert not requests, 'plain landing fetched the catalog'
    assert page.get_by_role('link', name='Explore the Store').get_attribute('href') == '/store/'
    assert page.get_by_role('link', name='Get Arclet OS').get_attribute('href') == '#boards'
    assert page.locator('img').count() == 4
    page.locator('footer').scroll_into_view_if_needed()
    for asset in page.locator('img').all():
        expect(asset).to_be_visible()
        asset.evaluate('(el) => el.decode()')
        assert asset.get_attribute('src').startswith('/id/home/assets/')
    for anchor in ('boards','developers','about','content'):
        count=len(requests)
        assert_landing('/#'+anchor)
        assert len(requests)==count,'reserved landing anchor queried catalog'
    assert_landing('/#bad%ZZ')
    assert_landing('/#missing-game')
    expect(page.locator('link[rel=canonical]')).to_have_attribute('href','https://arclet.ostapyrih.com/')

    for locale, name, store_name in (('en','MicroCity','Store'),('uk','МікроМісто','Магазин')):
        page.goto(base+'/?lang='+locale)
        expect(page.locator('html')).to_have_attribute('lang',locale)
        assert page.evaluate("localStorage.getItem('arclet-language')") == locale
        for width in (320,390,1440):
            page.set_viewport_size(dict(width=width,height=920))
            assert page.evaluate('document.documentElement.scrollWidth <= document.documentElement.clientWidth')
            assert page.locator('header .navlinks a').count()==4
        if locale=='en':
            page.locator('#lang').click()
            expect(page.locator('html')).to_have_attribute('lang','uk')
            page.locator('#lang').click()
            expect(page.locator('html')).to_have_attribute('lang','en')

        for width in (320,1120):
            page.set_viewport_size(dict(width=width,height=920))
            page.goto(base+'/store?ref=docs#microcity')
            expect(page.locator('.product-title h1')).to_have_text(name)
            assert page.url==base+'/store/?ref=docs#microcity',page.url
            expect(page.locator('link[rel=canonical]')).to_have_attribute('href','https://arclet.ostapyrih.com/store/')
            footer=page.get_by_role('contentinfo')
            expect(footer.get_by_role('link',name=store_name,exact=True)).to_have_attribute('href','/store/')
            assert page.evaluate('document.documentElement.scrollWidth <= document.documentElement.clientWidth')
            page.goto(base+'/#%6dicrocity')
            page.wait_for_url(base+'/store/#microcity')
            expect(page.locator('.product-title h1')).to_have_text(name)
            page.goto(base+'/?game=microcity')
            page.wait_for_url(base+'/store/#microcity')
            expect(page.locator('.product-title h1')).to_have_text(name)

    page.goto(base+'/?lang=uk#boards')
    page.evaluate("location.hash = 'microcity'")
    page.wait_for_url(base+'/store/#microcity')
    page.go_back()
    expect(page.locator('#headline')).to_be_visible()
    assert page.url==base+'/?lang=uk#boards'
    page.go_forward()
    expect(page.locator('.product-title h1')).to_have_text('МікроМісто')
    page.goto(base+'/store/#boards')
    expect(page.locator('.product-title h1')).to_have_text('Гра Плати')
    page.goto(base+'/store/#microcity')
    expect(page.locator('.product-title h1')).to_have_text('МікроМісто')
    page.get_by_role('link',name='Усі ігри',exact=False).click()
    expect(page.get_by_role('searchbox')).to_be_visible()
    page.go_back()
    expect(page.locator('.product-title h1')).to_have_text('МікроМісто')
    page.get_by_role('link',name='Увійти, щоб встановити').click()
    assert urlparse(page.url).path=='/id/' and '?game=microcity' in page.url
    for target in ('/id/','/profile/','/social/','/id/account/','/developer/games/microcity/?view=builds'):
        page.goto(base+target)
        expect(page.locator('input[name=nick]')).to_be_visible()
        assert page.url==base+target
    static = browser.new_page(java_script_enabled=False)
    for locale, url, title in (
            ('en', '/', 'Small hardware. Endless worlds.'),
            ('uk', '/?lang=uk', 'Мале залізо. Безмежні світи.')):
        response = static.goto(base + url)
        assert response.status == 200 and 'x-robots-tag' not in response.headers
        assert response.headers['content-language'] == locale
        expect(static.get_by_role('heading', name=title)).to_be_visible()
        expect(static.locator('html')).to_have_attribute('lang',locale)
        expect(static.locator('link[rel=canonical]')).to_have_attribute('href','https://arclet.ostapyrih.com'+url)
        expect(static.locator('meta[name=description]')).to_have_attribute('content',re.compile('^Arclet'))
        assert static.locator('link[rel=alternate][hreflang]').count()==3
        assert static.locator('main a[href="/store/"]').count() >= 1
        static.locator('#lang').click()
        expect(static.locator('html')).to_have_attribute('lang','uk' if locale=='en' else 'en')
    static.close()
    assert not errors,errors
    browser.close()
    print('ok  canonical Store, published-only legacy links, reserved landing anchors, history, locale, footer, sign-in and deep routes')
