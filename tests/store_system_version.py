"""Render public Store details against a fixture of the signed catalog, without writes."""
import os
from pathlib import Path
from catalog_browser_fixture import base as store_base, v1_documents
from playwright.sync_api import expect, sync_playwright

base = 'http://127.0.0.1:8787'
web = Path(__file__).resolve().parents[1] / 'web'
original = 'https://github.com/Lorandil/TinyDungeon'
port = 'https://github.com/ostapyrih/Arclet/tree/87d4b498a2154638f5d9d70ced82fd5f3e6805c1/games/tinydungeon'
requirement = {'en':'Requires Arclet OS 0.1.28 or newer.', 'uk':'Потрібна Arclet OS 0.1.28 або новіша.'}
title = {'en':'System version', 'uk':'Версія системи'}
display = {'en':'Arclet OS {} or newer', 'uk':'Arclet OS {} або новіша'}
english = f"A first-person dungeon crawler. Original game by Sven B (Lorandil). {requirement['en']}\n\nOriginal (MIT): {original}\nArclet port and MIT notice: {port}"
ukrainian = f"Підземелля від першої особи. Оригінальна гра — Sven B (Lorandil). {requirement['uk']}\n\nОригінал (MIT): {original}\nКод порту й ліцензія MIT: {port}"
pinned = {
    'id':'tinydungeon', 'name':{'en':'Tiny Dungeon','uk':'Tiny Dungeon'}, 'review_id':5, 'version':'0.1.0',
    'min_system':'0.0.0', 'description':{'en':english,'uk':ukrainian}, 'source_url':original, 'license':'MIT',
    'build_sha512':'f6431334b867fa7166741f9a077c6db9c2b2d3833cc09cbcf2c344a6b38d985dfde5967d7a150c0c3bce444cac73a6d1b39c30cd36db713d828abbc23f338f31',
    'sha512':'72d49f6bdb5c43e47e818ea533e7e3a5d300cd44f5bfe3197d501a91a0b2d972dc285fba40442f4ceec4cadd897a947b676a97240ac7990c9639699e6666c200'
}
with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page=browser.new_page(viewport=dict(width=360,height=740))
    page.set_default_timeout(6000)
    fixture = dict(pinned)
    def route(r):
        url = r.request.url
        if url.startswith(base+'/store/?test_language='):
            r.fulfill(path=web/'index.html')
        elif url in (base+'/id/app.js',base+'/id/app.css'):
            r.fulfill(path=web/'dist'/url.split('/')[-1])
        elif url.startswith(store_base):
            docs=v1_documents(dict(games=[fixture]))
            path=url.removeprefix(store_base)
            assert path in docs,path
            r.fulfill(json=docs[path],headers={'access-control-allow-origin':'*'})
        else:
            r.fulfill(status=401)
    page.route('**/*',route)
    page.add_init_script("localStorage.setItem('arclet-language',new URLSearchParams(location.search).get('test_language'))")
    for lang in ('en','uk'):
        for changed, expected, duplicate in (
            ({},'0.1.28',False),
            ({'min_system':'0.1.33'},'0.1.33',True),
            ({'min_system':'invalid'},None,True),
            ({'sha512':'0'*128},None,True),
            ({'review_id':6},None,True),
            ({'id':'another-game','min_system':'0.1.28'},'0.1.28',True),
        ):
            fixture.clear()
            fixture.update(pinned,**changed)
            page.goto(base+'/store/?test_language='+lang+'#'+fixture['id'])
            page.reload()
            info=page.locator('.product-details')
            expect(info).to_be_visible()
            row=info.locator('dl > div').filter(has_text=title[lang])
            if expected:
                expect(row.locator('dd')).to_have_text(display[lang].format(expected))
                assert row.evaluate("row=>row.previousElementSibling.querySelector('dd').textContent")=='0.1.0'
            else:
                expect(row).to_have_count(0)
            body=page.locator('.product-banner .intro p')
            expect(body).to_contain_text('Sven B (Lorandil)')
            expect(body).to_contain_text(original)
            expect(body).to_contain_text(port)
            if duplicate:
                expect(body).to_contain_text(requirement[lang])
            else:
                expect(body).not_to_contain_text(requirement[lang])
            expect(info.get_by_role('link')).to_have_attribute('href',original)
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    browser.close()
print('ok: EN/UK system version next to game version, exact provenance, structured precedence, no unpinned fallback; credits intact')
