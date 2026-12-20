"""Exercise the real Console/Store web screens with private and catalog fixtures."""
import os
from datetime import datetime, timedelta, timezone
from pathlib import Path
from urllib.parse import parse_qs, urlparse
from playwright.sync_api import expect, sync_playwright
from catalog_browser_fixture import use_v1_catalog

web=Path(__file__).resolve().parents[1]/'web'
base='https://arclet.test'
game=dict(id='blocks',name={'en':'Blocks'},size=1024,version='1.0.0')
settings=dict(number=3,name='Dev Console',owner=True,online=True,firmware='0.4.3',free=2048,
              canPlace=True,games={},queue=[])
writes=[]
errors=[]
payload=b'J2PK'+bytes(28)+b'Import demo'+bytes(211)

def response(route):
    req=route.request
    url=urlparse(req.url)
    if req.url==base+'/id/' or url.path=='/store/':
        return route.fulfill(path=web/'index.html')
    if url.path in ('/id/app.js','/id/app.css'):
        return route.fulfill(path=web/'dist'/url.path.rsplit('/',1)[1])
    if url.path=='/api/v1/id/me':
        return route.fulfill(json={'nick':'Importer'})
    if url.path=='/api/v1/id/devices':
        return route.fulfill(json={'devices':[settings]})
    if url.path=='/api/v1/id/storage-preference':
        body=req.post_data_json
        assert settings['owner'] and body['action']=='set'
        assert body['storage_revision']==settings['gameStorage']['revision']
        settings['gameStorage']['pending']=dict(policy=body['storage_target'],revision=40)
        writes.append(('preference',body))
        return route.fulfill(json={})
    if url.path=='/api/v1/id/import':
        assert req.post_data_buffer==payload
        writes.append(('import',parse_qs(url.query)))
        return route.fulfill(json={})
    if url.path=='/api/v1/id/enqueue':
        writes.append(('enqueue',req.post_data_json))
        return route.fulfill(json={})
    return route.fulfill(status=404,body='')

def storage(free,age=0):
    settings['storageSeen']=(datetime.now(timezone.utc)-timedelta(seconds=age)).isoformat()
    settings['storage']={'internal':dict(state='mounted',free=free,total=2048),'sd':dict(state='unknown')}

with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page=browser.new_page(viewport=dict(width=390,height=840))
    page.set_default_timeout(15000)
    page.set_default_navigation_timeout(45000)
    page.on('pageerror',lambda error:errors.append(str(error)))
    page.route('**/*',response)
    use_v1_catalog(page,[game])
    page.add_init_script("localStorage.setItem('arclet-language','en')")
    def open_import():
        page.goto(base+'/id/',wait_until='domcontentloaded')
        page.locator('summary.tools').click()
        return page.locator('form.game-upload')
    def pick(label,option):
        page.get_by_role('combobox',name=label,exact=True).click()
        page.get_by_role('option',name=option,exact=True).click()
    def choose(form):
        form.locator('input[type=file]').first.set_input_files(dict(name='game.bin',mimeType='application/octet-stream',buffer=payload))
        expect(form.get_by_text('Package size:',exact=False)).to_be_visible()
    storage(16)
    form=open_import()
    choose(form)
    button=form.get_by_role('button',name='Add game')
    expect(button).to_be_disabled()
    pick('Install to','Internal')
    button.click()
    expect(form.get_by_role('alert')).to_contain_text('Not enough space on Internal')
    assert not writes
    pick('Install to','SD')
    button.click()
    expect(form.get_by_role('status')).to_contain_text('Queued.')
    assert writes[-1]==('import',{'console':['3'],'storage_target':['sd']})
    storage(16,90)
    form=open_import()
    choose(form)
    pick('Install to','Internal')
    form.get_by_role('button',name='Add game').click()
    expect(form.get_by_role('status')).to_contain_text('Queued.')
    assert writes[-1]==('import',{'console':['3'],'storage_target':['internal']})
    page.goto(base+'/store/#blocks',wait_until='domcontentloaded')
    page.get_by_role('button',name='Install',exact=True).click()
    dialog=page.get_by_role('dialog',name='Choose a console')
    expect(dialog.get_by_text('Download size:',exact=False)).to_be_visible()
    submit=dialog.get_by_role('button',name='Install · Dev Console',exact=True)
    expect(submit).to_be_disabled()
    pick('Install to','SD')
    submit.click()
    expect(page.get_by_role('status')).to_contain_text('Storage: SD')
    assert writes[-1]==('enqueue',dict(console=3,game='blocks',operation='install',storage_target='sd'))
    settings['games']={'blocks':1}
    page.goto(base+'/store/#blocks',wait_until='domcontentloaded')
    page.get_by_role('button',name='Update',exact=True).click()
    expect(page.get_by_role('status')).to_contain_text('Added')
    assert writes[-1]==('enqueue',dict(console=3,game='blocks',operation='update'))
    settings.update(canPlace=False,games={})
    form=open_import()
    choose(form)
    expect(form.get_by_text('This console chooses the storage location.')).to_be_visible()
    form.get_by_role('button',name='Add game').click()
    expect(form.get_by_role('status')).to_contain_text('Queued.')
    assert writes[-1]==('import',{'console':['3']})
    settings.update(canPlace=True,canChangeGameStorage=True,gameStorage=dict(policy='internal',revision=38))
    storage(1024)
    form=open_import()
    expect(page.get_by_text('Confirmed on console: Internal.')).to_be_visible()
    pick('Games storage default','SD')
    expect(page.get_by_text('Waiting for the console to apply: SD.')).to_be_visible()
    expect(page.get_by_role('combobox',name='Games storage default')).to_be_disabled()
    choose(form)
    expect(form.get_by_role('combobox',name='Install to')).to_contain_text('Internal')
    form.get_by_role('button',name='Add game').click()
    expect(form.get_by_role('status')).to_contain_text('Queued.')
    assert writes[-2]==('preference',dict(console=3,action='set',storage_target='sd',storage_revision=38))
    assert writes[-1]==('import',{'console':['3'],'storage_target':['internal']})
    settings['gameStorage']=dict(policy='sd',revision=40)
    form=open_import()
    expect(page.get_by_text('Confirmed on console: SD.')).to_be_visible()
    choose(form)
    expect(form.get_by_role('combobox',name='Install to')).to_contain_text('SD')
    pick('Install to','Internal') # one job can override without changing the saved setting
    expect(page.get_by_text('Confirmed on console: SD.')).to_be_visible()
    settings.update(owner=False)
    open_import()
    expect(page.get_by_text('Confirmed on console: SD.')).to_be_visible()
    expect(page.get_by_role('combobox',name='Games storage default')).to_have_count(0)
    assert not errors,errors
    browser.close()
    print('ok  explicit import placement, preflight/stale reports, Store asks, updates in place, legacy explicit notice')
