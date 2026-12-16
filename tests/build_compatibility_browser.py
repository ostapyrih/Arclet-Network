"""Render developer upload/build, reviewer queue and Store facts with local HTTP fixtures."""
import os
from pathlib import Path
from catalog_browser_fixture import base as store_base, v1_documents
from playwright.sync_api import expect, sync_playwright

base = 'http://127.0.0.1:8787'
web = Path(__file__).resolve().parents[1] / 'web'
sha = 'b'*128
compatibility = dict(
    sdk_version='0.1.2', min_system='0.1.36', min_system_floor='0.1.36', display=['mono','color'],
    requires=dict(axes=0,buttons=['a','b'],features=['audio']), uses=dict(axes=0,buttons=[],features=[]),
)
build = dict(sha512=sha, version=256, architectures='ESP32, ESP32-S3', bytes=5444, published=False,
             policy=0, compatibility=compatibility)
project = dict(game='jumper', title='Jumper', owned=True, title_en='Jumper', assets={}, submissions=[],
               testers=[], listing_review_allowed=False, listing_has_changes=False)
show_new = False
uploads = []
def fixture(r):
    global show_new
    url = r.request.url
    if url.startswith(base+'/developer/') or url.startswith(base+'/store/?test_language='):
        r.fulfill(path=web/'index.html')
    elif url in (base+'/id/app.js',base+'/id/app.css'):
        r.fulfill(path=web/'dist'/url.split('/')[-1])
    elif url == base+'/api/v1/id/me':
        r.fulfill(json={'nick':'Example'})
    elif url == base+'/api/v1/id/developer':
        action = r.request.post_data_json['action']
        if action == 'get':
            r.fulfill(json=dict(developer=dict(project, builds=[build] if show_new else [])))
        elif action == 'queue':
            r.fulfill(json=dict(developer=[dict(build,id=2,project='jumper',title='Jumper',nick='Example',
                                               listing_only=False,status='review',assets={})]))
        else:
            r.fulfill(json=dict(developer=[project],reviewer=True))
    elif url == base+'/api/v1/developer/services/jumper':
        r.fulfill(json=dict(revision=0,listing=dict(name=dict(en='Jumper',uk=''),description=dict(en='',uk=''),assets={})))
    elif url == base+'/api/v1/developer/builds/jumper':
        uploads.append(r.request.post_data_buffer)
        if uploads[-1] == b'old':
            r.fulfill(status=422,body='Missing build compatibility metadata. Rebuild with the current pinned Arclet SDK.')
        else:
            show_new = True
            r.fulfill(status=200,json=dict(sha512=sha,compatibility=compatibility))
    elif url.startswith(store_base):
        docs=v1_documents(dict(games=[dict(id='jumper',name=dict(en='Jumper'),version='0.1.0',min_system='0.1.36',
                                          compatibility=compatibility)]))
        path=url.removeprefix(store_base)
        assert path in docs,path
        r.fulfill(json=docs[path],headers={'access-control-allow-origin':'*'})
    else:
        r.fulfill(status=404)

with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page = browser.new_page(viewport=dict(width=360,height=800))
    page.set_default_timeout(6000)
    page.route('**/*',fixture)
    page.add_init_script("localStorage.setItem('arclet-language',new URLSearchParams(location.search).get('test_language') ?? 'en')")
    page.goto(base+'/developer/games/jumper/?view=builds')
    uploader=page.locator('#build-upload input[type=file]')
    uploader.set_input_files(dict(name='old.arc',mimeType='application/octet-stream',buffer=b'old'))
    expect(page.get_by_role('alert')).to_contain_text('Rebuild with the current pinned Arclet SDK.')
    expect(page.locator('.release-build')).to_have_count(0)
    uploader.set_input_files(dict(name='new.arc',mimeType='application/octet-stream',buffer=b'new'))
    page.locator('.release-build > summary').click()
    facts=page.locator('.release-build .build-compatibility')
    expect(facts).to_contain_text('Arclet OS 0.1.36 or newer')
    expect(facts).to_contain_text('0.1.2')
    expect(facts).to_contain_text('Audio · Buttons: A, B')
    expect(facts).to_contain_text('Optional capabilities')
    expect(facts).to_contain_text('None')
    page.goto(base+'/developer/review/')
    expect(page.locator('.dev-review .build-compatibility')).to_contain_text('0.1.2')
    page.goto(base+'/store/?test_language=uk#jumper')
    info=page.locator('.product-details')
    expect(info).to_contain_text('Версія SDK')
    expect(info).to_contain_text('Arclet OS 0.1.36 або новіша')
    expect(info).to_contain_text('Звук · Кнопки: A, B')
    expect(info).to_contain_text('Додаткові можливості')
    expect(info).to_contain_text('Немає')
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    assert uploads == [b'old',b'new']
    browser.close()
print('ok: upload error and build facts, reviewer facts, and Ukrainian Store facts')
