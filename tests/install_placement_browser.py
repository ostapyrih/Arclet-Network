"""Run via TestInstallPlacementBrowser after `npm --prefix web run build`.
Console and Store use real API and PostgreSQL; only the public catalog is mocked.
"""
import os
import secrets
import struct
import zlib
from pathlib import Path
from urllib.parse import urlparse
from playwright.sync_api import expect, sync_playwright
from catalog_browser_fixture import use_v1_catalog

SITE = os.environ['ARCLET_INSTALL_TEST_URL']
assert urlparse(SITE).hostname == '127.0.0.1' and SITE.startswith('https://')
PIN = os.environ['ARCLET_INSTALL_TEST_SPKI']
SNAPSHOTS = os.getenv('SNAPSHOTS')
BEFORE = os.getenv('ARCLET_INSTALL_BROWSER_BEFORE') == '1'
SHIPPED = os.getenv('ARCLET_IMPORT_STORAGE_BEFORE') == '1'
GAME = dict(id='blocks',name={'en':'Blocks','uk':'Блоки'},size=1024,version='1.0.0')
TITLE = 'Where do you want to install?'
NATIVE = 'blocks'
IMPORTED = 'java-0000007b'
image = struct.pack('<4sII', b'AJ2I', 1, 104).ljust(104, b'\0')
header = bytearray(128)
struct.pack_into('<4sIII4sIII', header, 0, b'J2PK', 1, 132+len(image), 1,
                 b'AJSL', 1, len(image), zlib.crc32(image))
header[32:38] = b'Bounce'
struct.pack_into('<II', header, 112, 123, 0)
payload = bytes(header) + struct.pack('<I', len(image)) + image


def run(browser):
    owner=browser.new_context(viewport=dict(width=390,height=840),ignore_https_errors=True)
    host=browser.new_context(ignore_https_errors=True)
    page=owner.new_page()
    page.set_default_timeout(12000)
    errors=[]
    writes=[]
    page.on('pageerror',lambda error:errors.append(str(error)))
    def browser_write(request):
        url=urlparse(request.url)
        if request.method=='POST' and url.path in ('/api/v1/id/import','/api/v1/id/enqueue'):
            writes.append((url.path,url.query if url.path.endswith('/import') else request.post_data_json))
    page.on('request',browser_write)
    page.route('**/*',lambda route:route.continue_() if route.request.url.startswith(SITE+'/') else route.abort())
    use_v1_catalog(page,[GAME])
    page.add_init_script("if (!localStorage.getItem('arclet-language')) localStorage.setItem('arclet-language','en')")
    def api(context,op,body=None,status=200):
        response=context.request.post(SITE+'/api/v1/id/'+op,data=body or {})
        assert response.status==status,(op,response.status,response.text())
        return response.json()

    login=dict(nick='Install_'+secrets.token_hex(4),password=secrets.token_hex(16))
    api(owner,'register',login)
    desk=dict(device=secrets.token_hex(32),slot=0)
    desk['token']=api(host,'login',login|desk)['token']
    phone=dict(device=secrets.token_hex(32),slot=0)
    mounted=lambda free:dict(state='mounted',free=free,total=2048)
    snapshot=dict(internal=mounted(16),sd=mounted(2048))
    def device():return next(d for d in api(owner,'devices')['devices'] if d['number']==number)
    def sync(preference=None,storage=snapshot,games=None,activation=True):
        body=desk|dict(firmware='0.2.7',free=storage['internal']['free'],games=games or {},storage=storage,action='home')
        if preference is not None:body['gameStorage']=preference
        return api(host,'sync?java=1'+('&placement=1&gameprefs=1' if activation else ''),body)
    first=sync(dict(policy='ask',baseRevision=0))['gameStorage']
    number=api(owner,'devices')['devices'][0]['number']
    api(owner,'console-name',dict(console=number,action='rename',text='Desk Console'))
    def current(game,opr,storage=None,state='queued'):
        jobs=[row for row in device()['queue'] if row['game']==game and row['operation']==opr and row['state']==state]
        assert len(jobs)==1,jobs
        job=jobs[0]
        assert job.get('storage_target')==storage,job
        if opr=='import':assert job['package_bytes']==len(payload),job
        return job
    def cancel(job):api(owner,'cancel',dict(console=number,job=job['id']))
    def shot(label,form=None):
        if SNAPSHOTS:
            if form:form.scroll_into_view_if_needed()
            page.screenshot(path=str(Path(SNAPSHOTS)/('arclet-install-'+label+'.png')),animations='disabled')
    def open_import():
        page.goto(SITE+'/id/',wait_until='domcontentloaded')
        page.locator('summary.tools').click()
        form=page.locator('form.game-upload')
        form.locator('input[type=file]').first.set_input_files(dict(name='bounce.j2p',mimeType='application/octet-stream',buffer=payload))
        expect(form.get_by_text('The screen size from the package will be kept.')).to_be_visible()
        return form
    def game_button(label='Install'):
        page.goto(SITE+'/store/#blocks',wait_until='domcontentloaded')
        return page.locator('.intro').get_by_role('button',name=label,exact=True)
    def dialog():return page.get_by_role('dialog',name=TITLE)
    def press_install(button):
        button.click()
        expect(dialog()).to_be_visible()
        return dialog()
    def plain_install(button):
        button.click()
        expect(dialog()).to_have_count(0)
        expect(page.get_by_role('dialog',name='Choose a console')).to_have_count(0)
    def ready(rest):expect(rest.get_by_role('status')).to_contain_text('Queued.')
    def queue_status():expect(page.locator('.intro').get_by_role('status')).to_contain_text('Added')
    if SHIPPED:
        page.goto(SITE+'/id/',wait_until='domcontentloaded')
        summary=page.locator('summary.tools')
        summary.click()
        shared=page.locator('details').filter(has=summary)
        expect(shared.get_by_role('heading',name='Games storage default')).to_be_visible()
        expect(shared.get_by_role('heading',name='Import Game')).to_be_visible()
        if SNAPSHOTS:
            shared.screenshot(path=str(Path(SNAPSHOTS)/'arclet-import-storage-before.png'),animations='disabled')
        print('reproduced: shipped Console Tools opens both the storage default and Import Game in one panel')
        return

    if not BEFORE:
        page.goto(SITE+'/id/',wait_until='domcontentloaded')
        panel=page.locator('.console-import')
        preferences=page.locator('.console-preferences')
        expect(panel.locator('.storage-setting')).to_have_count(0)
        expect(preferences.locator('.storage-setting')).to_be_hidden()
        preferences.locator('summary').press('Enter')
        expect(preferences.get_by_role('combobox',name='Games storage default')).to_have_text('Ask each time')
        expect(panel.locator('form')).to_be_hidden()
        preferences.locator('summary').press('Enter')
        panel.locator('summary').press('Enter')
        expect(panel.get_by_role('heading',name='Import Game')).to_be_visible()
        expect(preferences.locator('.storage-setting')).to_be_hidden()
        expect(panel.locator('.storage-setting')).to_have_count(0)
        expect(panel.get_by_text('Games storage default',exact=False)).to_have_count(0)
        expect(dialog()).to_have_count(0)
        if SNAPSHOTS:
            panel.screenshot(path=str(Path(SNAPSHOTS)/'arclet-import-storage-after.png'),animations='disabled')
    form=open_import()
    if BEFORE:
        expect(form.get_by_role('combobox',name='Install to')).to_be_visible()
        shot('01-before-console',form.get_by_role('combobox',name='Install to'))
        game_button().click()
        old=page.get_by_role('dialog',name='Choose a console')
        expect(old.get_by_role('combobox',name='Install to')).to_be_visible()
        shot('03-before-store')
        return

    button=form.get_by_role('button',name='Install',exact=True)
    expect(button).to_be_enabled()
    expect(form.get_by_role('combobox',name='Install to')).to_have_count(0)
    expect(dialog()).to_have_count(0)
    shot('02-after-console',button)
    modal=press_install(button)
    expect(modal.get_by_role('button',name='Cancel')).to_be_focused()
    expect(modal.get_by_role('radio',name='Flash',exact=True)).to_be_disabled()
    expect(modal.get_by_role('button',name='Install')).to_be_disabled()
    assert not writes
    shot('04-after-import-modal')
    page.keyboard.press('Escape')
    expect(dialog()).to_have_count(0)
    expect(button).to_be_focused()
    assert not writes
    modal=press_install(button)
    sd=modal.get_by_role('radio',name='SD',exact=True)
    sd.focus();page.keyboard.press('Space');expect(sd).to_be_checked()
    modal.get_by_role('button',name='Install').press('Enter')
    ready(form)
    job=current(IMPORTED,'import','sd')
    assert len(writes)==1 and writes[-1][1]==f'console={number}&storage_target=sd',writes
    cancel(job)
    assert device()['gameStorage']['revision']==first['revision']

    # Pending website edit is not the physical console's effective setting yet.
    state=api(owner,'storage-preference',dict(console=number,action='set',storage_target='internal',storage_revision=first['revision']))['gameStorage']
    assert state['policy']=='ask' and state['pending']['policy']=='internal',state
    trigger=game_button()
    modal=press_install(trigger)
    expect(modal.get_by_text('Download size:',exact=False)).to_be_visible()
    shot('05-after-store-modal')
    modal.get_by_role('button',name='Cancel').click()
    expect(dialog()).to_have_count(0)
    expect(trigger).to_be_focused()
    modal=press_install(trigger)
    modal.get_by_role('radio',name='SD',exact=True).check()
    modal.get_by_role('button',name='Install').click()
    queue_status()
    assert writes[-1][1]==dict(console=number,game=NATIVE,catalog_revision='1'*64,version=65536,operation='install',storage_target='sd'),writes
    cancel(current(NATIVE,'install','sd'))

    # Fixed Flash after the console acknowledges it. Exact package preflight first.
    state=sync(dict(policy='internal',baseRevision=first['revision'],ackRevision=state['pending']['revision']))['gameStorage']
    assert state['policy']=='internal'
    form=open_import()
    plain_install(form.get_by_role('button',name='Install',exact=True))
    expect(form.get_by_role('alert')).to_contain_text('Not enough space')
    assert len(writes)==2,writes
    plenty=dict(internal=mounted(2048),sd=mounted(2048))
    sync(storage=plenty)
    form=open_import()
    plain_install(form.get_by_role('button',name='Install',exact=True))
    ready(form)
    cancel(current(IMPORTED,'import','internal'))
    plain_install(game_button());queue_status()
    cancel(current(NATIVE,'install','internal'))

    # Fixed SD unavailable: no prompt, job, or silent Flash fallback.
    disconnected=dict(internal=mounted(2048),sd=dict(state='unavailable'))
    state=sync(dict(policy='sd',baseRevision=state['revision'],dirty=True),storage=disconnected)['gameStorage']
    form=open_import()
    plain_install(form.get_by_role('button',name='Install',exact=True))
    expect(form.get_by_role('alert')).to_contain_text('Selected storage is unavailable.')
    plain_install(game_button())
    expect(page.locator('.intro').get_by_role('alert')).to_contain_text('Selected storage is unavailable.')
    assert len(writes)==4,writes
    sync(storage=plenty)
    plain_install(game_button());queue_status()
    cancel(current(NATIVE,'install','sd'))

    # Update doesn't consult SD readiness or send a destination.
    sync(storage=disconnected,games={NATIVE:1})
    plain_install(game_button('Update'));queue_status()
    assert writes[-1][1]==dict(console=number,game=NATIVE,catalog_revision='1'*64,version=65536,operation='update'),writes
    cancel(current(NATIVE,'update'))
    sync(storage=plenty)

    # Modern but no confirmed policy: sync message, not a placement dialog.
    phone['token']=api(host,'login',login|phone)['token']
    api(host,'sync?placement=1',phone|dict(firmware='0.2.7',free=2048,games={}))
    other=next(d for d in api(owner,'devices')['devices'] if d['number']!=number)
    api(owner,'console-name',dict(console=other['number'],action='rename',text='Travel Console'))
    sync(dict(policy='ask',baseRevision=state['revision'],dirty=True),storage=plenty)
    trigger=game_button();trigger.click()
    chooser=page.get_by_role('dialog',name='Choose a console')
    expect(chooser).to_be_visible();expect(chooser.get_by_role('combobox',name='Install to')).to_have_count(0)
    chooser.get_by_role('button',name='Install · Travel Console').click()
    expect(chooser).to_have_count(0);expect(dialog()).to_have_count(0)
    expect(page.locator('.intro').get_by_role('alert')).to_contain_text('has not reported its storage setting')
    assert len(writes)==6,writes
    trigger.click();chooser.get_by_role('button',name='Install · Desk Console').click()
    expect(dialog()).to_be_visible();expect(chooser).to_have_count(0)
    page.keyboard.press('Escape');expect(dialog()).to_have_count(0);expect(trigger).to_be_focused()
    assert len(writes)==6,writes

    # Older console without explicit-placement capability retains old requests.
    api(host,'sync',phone|dict(firmware='0.2.6',free=2048,games={}))
    trigger=game_button();trigger.click();chooser.get_by_role('button',name='Install · Travel Console').click()
    expect(dialog()).to_have_count(0);queue_status()
    assert writes[-1][1]==dict(console=other['number'],game=NATIVE,catalog_revision='1'*64,version=65536,operation='install'),writes
    assert not errors,errors
    print('ok  real Console/Store: Ask only, keyboard/cancel, pending vs confirmed, capacity/no fallback, update and legacy payloads')


with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.environ.get('CHROMIUM','/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--disable-software-rasterizer','--ignore-certificate-errors-spki-list='+PIN])
    try: run(browser)
    finally: browser.close()
