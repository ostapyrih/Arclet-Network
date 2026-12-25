"""Render developer upload/build, reviewer queue and Store facts with local HTTP fixtures."""
import os
from pathlib import Path
from catalog_browser_fixture import proxy_path, proxy_headers, v1_documents
from playwright.sync_api import expect, sync_playwright

base = 'http://127.0.0.1:8787'
web = Path(__file__).resolve().parents[1] / 'web'
sha = 'b'*128
compatibility = dict(
    sdk_version='0.1.3', min_system='0.1.36', min_system_floor='0.1.36', display=['mono','color'],
    requires=dict(axes=0,buttons=['a','b'],features=['audio']), uses=dict(axes=0,buttons=[],features=[]),
)
# Current Network API shape: no expanded display/requires/uses fields.
abi1_compatibility = dict(sdk_version='0.2.0', min_system='0.2.0', min_system_floor='0.2.0',
                          permissions=['net'], manifest='00'*356)
inspection = dict(
    schema=1, format='ACL0', format_version=1, native_abi='1.0', package_api_mode='native',
    targets=[dict(architecture='esp32', layout='ram', code_bytes=1000, data_bytes=200, bss_bytes=4, resource_bytes=0),
             dict(architecture='esp32s3', layout='streamed_resources', code_bytes=1100, data_bytes=300, bss_bytes=4, resource_bytes=172)],
    wasm=dict(version=1, bytes=900, rpc_export=True),
    sessions_policy=dict(max_players=8, player_create=True, relay=True, wasm=True),
    declared_network_hosts=['assets.example.test'],
)
build = dict(sha512=sha, release_digest='1'*128, target='esp32s3', version=256, architectures='ESP32, ESP32-S3', bytes=5444, published=False,
             policy=0, compatibility=abi1_compatibility, package_inspection=inspection)
legacy = dict(build, sha512='c'*128, release_digest='2'*128, version=2, package_inspection=None,
              compatibility=dict(compatibility,sdk_version='0.1.2'))
pre_compatibility = dict(legacy, sha512='d'*128, release_digest='3'*128, version=1, compatibility=None)

project = dict(game='jumper', title='Jumper', owned=True, title_en='Jumper', genre='arcade', assets={'screen1':'one','screen2':'two'}, submissions=[],
               testers=[], listing_review_allowed=False, listing_has_changes=False)
show_new = False
uploads, rejected_review_actions = [], []
def fixture(r):
    global show_new
    url = r.request.url
    if url.startswith((base+'/developer/',base+'/admin/')) or url.startswith(base+'/store/?test_language='):
        r.fulfill(path=web/'index.html')
    elif url in (base+'/id/app.js',base+'/id/app.css'):
        r.fulfill(path=web/'dist'/url.split('/')[-1])
    elif url == base+'/api/v1/id/me':
        r.fulfill(json={'nick':'Example','role':'reviewer'})
    elif url == base+'/api/v1/id/developer':
        action = r.request.post_data_json['action']
        if action == 'submit':
            rejected_review_actions.append(action)
            r.fulfill(status=422,json={'error':'New uploads and build releases require Arclet SDK 0.2.1. Rebuild with the current pinned Arclet SDK and upload the new .arc.'})
        elif action == 'get':
            r.fulfill(json=dict(developer=dict(project, uploads=[], builds=[build, legacy, pre_compatibility] if show_new else [])))
        else:
            r.fulfill(json=dict(developer=[project]))
    elif url == base+'/api/v1/id/admin':
        action = r.request.post_data_json['action']
        if action == 'publish':
            rejected_review_actions.append(action)
            r.fulfill(status=422,json={'error':'New uploads and build releases require Arclet SDK 0.2.1.'})
        else:
            r.fulfill(json=dict(role='reviewer',admin=[dict(sha512='1'*128,version=256,builds=[build],id=2,project='jumper',title='Jumper',nick='Example',
                                               listing_only=False,status='review',assets={})]))
    elif url == base+'/api/v1/developer/services/jumper':
        r.fulfill(json=dict(revision=0,listing=dict(name=dict(en='Jumper',uk=''),description=dict(en='',uk=''),assets={})))
    elif url == base+'/api/v1/developer/releases/jumper':
        assert r.request.headers['content-type']=='application/vnd.arclet.source'
        uploads.append(r.request.post_data_buffer)
        if uploads[-1] == b'old':
            r.fulfill(status=422,body='This game is pinned to SDK 0.1.9. Use a published SDK from 0.2.0.')
        elif uploads[-1] == b'contradiction':
            r.fulfill(status=422,body='The Game ID in game.json does not match this project.')
        else:
            show_new = True
            r.fulfill(status=201,json={})
    elif proxy_path(url):
        docs=v1_documents(dict(games=[dict(id='jumper',name=dict(en='Jumper'),version='0.0.1',min_system='0.1.36')]))
        path=proxy_path(url)
        assert path in docs,path
        r.fulfill(json=docs[path],headers=proxy_headers)
    else:
        r.fulfill(status=404)

with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page = browser.new_page(viewport=dict(width=360,height=800))
    page.set_default_timeout(6000)
    crashes = []
    page.on('pageerror', lambda error: crashes.append(str(error)))
    page.route('**/*',fixture)
    page.add_init_script("localStorage.setItem('arclet-language',new URLSearchParams(location.search).get('test_language') ?? 'en')")
    page.goto(base+'/developer/games/jumper/?view=builds')
    uploader=page.locator('#build-upload input[type=file]')
    uploader.set_input_files(dict(name='old.arcb',mimeType='application/octet-stream',buffer=b'old'))
    expect(page.get_by_role('alert')).to_contain_text('Use a published SDK from 0.2.0.')
    expect(page.locator('.release-build')).to_have_count(0)
    uploader.set_input_files(dict(name='bad.arcb',mimeType='application/octet-stream',buffer=b'contradiction'))
    expect(page.get_by_role('alert')).to_contain_text('The Game ID in game.json does not match this project.')
    expect(page.locator('.release-build')).to_have_count(0)
    uploader.set_input_files(dict(name='new.arcb',mimeType='application/octet-stream',buffer=b'new'))
    builds=page.locator('.release-build')
    expect(builds).to_have_count(3)
    builds.nth(0).locator('summary').first.click()
    verified=builds.nth(0).locator('.build-inspection-verified')
    declared=builds.nth(0).locator('.build-inspection-declared')
    expect(verified).to_contain_text('Checked package structure')
    expect(verified).to_contain_text('ACL0')
    expect(verified).to_contain_text('Streamed resources')
    expect(verified).to_contain_text('172 B of resources')
    expect(verified).to_contain_text('RPC export')
    expect(verified).not_to_contain_text('Legacy checkpoint')
    expect(verified).to_contain_text('Max players: 8')
    expect(verified).to_contain_text('without running the game')
    expect(verified).not_to_contain_text('assets.example.test')
    expect(declared).to_contain_text('Declared compatibility')
    expect(declared).to_contain_text('assets.example.test')
    expect(declared).to_contain_text('does not verify how the game uses them or grant network access')
    facts=declared.locator('.build-compatibility').first
    expect(facts).to_contain_text('Arclet OS 0.2.0 or newer')
    expect(facts).to_contain_text('0.2.0')
    expect(facts).to_contain_text('Declared permissions')
    expect(facts).to_contain_text('Network access')
    expect(facts).not_to_contain_text('Required capabilities')
    # Fresh direct navigation after the same persisted upload cannot crash either.
    page.reload()
    expect(builds).to_have_count(3)
    for i in [1,2]:
        legacy_build=builds.nth(i)
        legacy_build.locator('summary').first.click()
        expect(legacy_build).to_contain_text('No server inspection report was recorded')
        expect(legacy_build.locator('.build-inspection-verified')).to_have_count(0)
        expect(legacy_build.locator('.build-inspection-declared')).to_contain_text('Declared compatibility')
    expect(builds.nth(1)).to_contain_text('Arclet OS 0.1.36 or newer')
    expect(builds.nth(1)).to_contain_text('Audio · Buttons: A, B')
    expect(builds.nth(1)).to_contain_text('Optional capabilities')
    builds.nth(1).get_by_role('button',name='Submit for review').click()
    expect(page.get_by_role('alert')).to_contain_text('This build needs Arclet SDK 0.2.1.')
    expect(builds.nth(2)).to_contain_text('did not record SDK compatibility details')
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    page.goto(base+'/admin/?test_language=uk')
    expect(page.locator('.dev-review .build-inspection-declared')).to_contain_text('0.2.0')
    expect(page.locator('.dev-review .build-inspection-declared')).to_contain_text('Заявлені дозволи')
    expect(page.locator('.dev-review .build-inspection-verified')).to_contain_text('Перевірено в пакеті')
    expect(page.locator('.dev-review').get_by_role('link',name='Завантажити збірку')).to_have_attribute('href',f'/api/v1/developer/builds/jumper/{sha}')
    page.get_by_role('button',name='Опублікувати в магазині').click()
    expect(page.get_by_role('alert')).to_contain_text('її SDK застарий')
    page.goto(base+'/developer/games/jumper/?view=builds&test_language=uk')
    page.locator('.release-build > summary').first.click()
    expect(page.locator('.build-inspection-verified')).to_contain_text('Перевірено в пакеті')
    expect(page.locator('.release-build .build-inspection-declared').first).to_contain_text('Заявлена сумісність')
    page.goto(base+'/store/?test_language=uk#jumper')
    expect(page.locator('.product-details')).to_contain_text('Arclet OS 0.1.36 або новіша')
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    expect(page.locator('.build-inspection')).to_have_count(0)
    assert not crashes, crashes
    assert uploads == [b'old',b'contradiction',b'new']
    assert rejected_review_actions==['submit','publish']
    browser.close()
print('ok: upload error copy, checked vs declared facts, legacy, review, EN/UK and unchanged public Store')
