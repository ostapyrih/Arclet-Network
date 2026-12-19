"""Render developer upload/build, reviewer queue and Store facts with local HTTP fixtures."""
import os
from pathlib import Path
from catalog_browser_fixture import base as store_base, v1_documents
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
build = dict(sha512=sha, version=256, architectures='ESP32, ESP32-S3', bytes=5444, published=False,
             policy=0, compatibility=abi1_compatibility, package_inspection=inspection)
legacy = dict(build, sha512='c'*128, version=2, package_inspection=None,
              compatibility=dict(compatibility,sdk_version='0.1.2'))
pre_compatibility = dict(legacy, sha512='d'*128, version=1, compatibility=None)

project = dict(game='jumper', title='Jumper', owned=True, title_en='Jumper', genre='arcade', assets={'screen1':'one','screen2':'two'}, submissions=[],
               testers=[], listing_review_allowed=False, listing_has_changes=False)
show_new = False
uploads, rejected_review_actions = [], []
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
        if action in ('submit','publish'):
            rejected_review_actions.append(action)
            r.fulfill(status=422,json={'error':'New uploads and build releases require Arclet SDK 0.2.0. Rebuild with the current pinned Arclet SDK and upload the new .arc.'})
        elif action == 'get':
            r.fulfill(json=dict(developer=dict(project, builds=[build, legacy, pre_compatibility] if show_new else [])))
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
        elif uploads[-1] == b'contradiction':
            r.fulfill(status=422,body='Package multiplayer capabilities do not match its WASM segment or session policy. Rebuild with the current pinned Arclet SDK and upload the new .arc.')
        else:
            show_new = True
            r.fulfill(status=200,json=dict(sha512=sha,compatibility=abi1_compatibility,package_inspection=inspection))
    elif url.startswith(store_base):
        docs=v1_documents(dict(games=[dict(id='jumper',name=dict(en='Jumper'),version='0.0.1',min_system='0.1.36',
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
    crashes = []
    page.on('pageerror', lambda error: crashes.append(str(error)))
    page.route('**/*',fixture)
    page.add_init_script("localStorage.setItem('arclet-language',new URLSearchParams(location.search).get('test_language') ?? 'en')")
    page.goto(base+'/developer/games/jumper/?view=builds')
    uploader=page.locator('#build-upload input[type=file]')
    uploader.set_input_files(dict(name='old.arc',mimeType='application/octet-stream',buffer=b'old'))
    expect(page.get_by_role('alert')).to_contain_text('Rebuild with the current pinned Arclet SDK.')
    expect(page.locator('.release-build')).to_have_count(0)
    uploader.set_input_files(dict(name='bad.arc',mimeType='application/octet-stream',buffer=b'contradiction'))
    expect(page.get_by_role('alert')).to_contain_text('do not match its WASM segment or session policy.')
    expect(page.locator('.release-build')).to_have_count(0)
    uploader.set_input_files(dict(name='new.arc',mimeType='application/octet-stream',buffer=b'new'))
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
    expect(page.get_by_role('alert')).to_contain_text('This build needs Arclet SDK 0.2.0.')
    expect(builds.nth(2)).to_contain_text('did not record SDK compatibility details')
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    page.goto(base+'/developer/review/?test_language=uk')
    expect(page.locator('.dev-review .build-inspection-declared')).to_contain_text('0.2.0')
    expect(page.locator('.dev-review .build-inspection-declared')).to_contain_text('Заявлені дозволи')
    expect(page.locator('.dev-review .build-inspection-verified')).to_contain_text('Перевірено в пакеті')
    page.get_by_role('button',name='Опублікувати в магазині').click()
    expect(page.get_by_role('alert')).to_contain_text('Для цієї збірки потрібен Arclet SDK 0.2.0.')
    page.goto(base+'/developer/games/jumper/?view=builds&test_language=uk')
    page.locator('.release-build > summary').first.click()
    expect(page.locator('.build-inspection-verified')).to_contain_text('Перевірено в пакеті')
    expect(page.locator('.release-build .build-inspection-declared').first).to_contain_text('Заявлена сумісність')
    page.goto(base+'/store/?test_language=uk#jumper')
    info=page.locator('.product-details')
    expect(info).to_contain_text('Версія SDK')
    expect(info).to_contain_text('Arclet OS 0.1.36 або новіша')
    expect(info).to_contain_text('Звук · Кнопки: A, B')
    expect(info).to_contain_text('Додаткові можливості')
    expect(info).to_contain_text('Немає')
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    expect(page.locator('.build-inspection')).to_have_count(0)
    assert not crashes, crashes
    assert uploads == [b'old',b'contradiction',b'new']
    assert rejected_review_actions==['submit','publish']
    browser.close()
print('ok: upload error copy, checked vs declared facts, legacy, review, EN/UK and unchanged public Store')
