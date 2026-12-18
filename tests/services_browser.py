"""Run after (cd web && npm run build); intercept every request, including catalog."""
import os
from pathlib import Path
from catalog_browser_fixture import use_v1_catalog
from playwright.sync_api import expect, sync_playwright

base = 'http://127.0.0.1:8787'
game = 'orbital-garden'
url = base + '/developer/games/' + game + '/?view=services'
web = Path(__file__).resolve().parents[1] / 'web'
project = dict(game=game, title='Orbital Garden', owned=True)
config = dict(revision=3, services=dict(matches=False, storage=True),
              manifest=dict(version='1.0.1', server='server/demo.cpp',
                            sessions=dict(max_players=4, relay=True, wasm=True, player_create=True, save=False)),
              listing=dict(name={}, description={}, assets={}))
# Separate expected build and runtime registration. No assumptions about the RPC body.
samples = [
    dict(version=0x10001, kind='sessions', stage='development', registered=True, published=False, queue_eligible=True,
         wasm=True, wasm_registered=True, rpc=None, capacity=4, player_create=True, relay=True, can_save=False),
    dict(version=0x10000, kind='world', stage='production', registered=True, published=True,
         wasm=True, wasm_registered=True, rpc=True, capacity=8, player_create=True, relay=False, can_save=True),
    dict(version=0x10002, kind='sessions', stage='unregistered', registered=False, published=False,
         wasm=True, wasm_registered=False, rpc=None, capacity=4, player_create=False, relay=True, can_save=False),
]
mode = dict(usage='fail', queue_write=204, write=200, reads=0, nick='Sample', environment='Production')
held, writes, errors, probes, queue_writes = [], [], [], [], []
queues = []
runtime_templates, runtime_servers, runtime_calls = [], [], []



def route(r):
    u = r.request.url
    if u.startswith(base + '/developer/'):
        return r.fulfill(path=web/'index.html')
    if u in (base+'/id/app.js', base+'/id/app.css'):
        return r.fulfill(path=web/'dist'/u.split('/')[-1])
    assert not u.endswith('/id/cloud-data-console'), 'Production attempted a Development request'
    if '/api/v1/developer/cloud-data/' in u:
        assert r.request.post_data_json==dict(environment='testers',action='status')
        return r.fulfill(status=404,json={'error':'disabled'})
    if u.endswith('/id/me'):
        return r.fulfill(json={'nick':mode['nick']})
    if u.endswith('/id/developer'):
        body = r.request.post_data_json
        if body['action']=='probeRuntime':
            assert mode['environment']=='Development'
            assert body==dict(action='probeRuntime',game=game,version=0x10001,code='a'*128)
            probes.append(body)
            return r.fulfill(json={'code':'ok'})
        assert body['action'] in ('list', 'get'), body
        data = [project] if body['action']=='list' else dict(project, assets={}, builds=[], submissions=[], testers=[])
        return r.fulfill(json=dict(developer=data))
    if u.endswith('/developer/runtime/'+game):
        body=r.request.post_data_json
        action=body['action']
        if action=='list':
            return r.fulfill(json=dict(workerReady=True,environment=mode['environment'],templates=runtime_templates,instances=runtime_servers))
        runtime_calls.append(body)
        if action=='configure':
            runtime_templates[:]=[body['spec']]
        if action=='start':
            runtime_servers[:]=[dict(id=13,key=body['key'],template=body['template'],version=0x10001,
                                    desired='running',state='ready',generation=1,players=0,seats=4,cpuMillis=2)]
        if action=='events':
            return r.fulfill(json=dict(events=[dict(event='started',at='2026-12-18T13:45:00Z')]))
        if action=='stop':
            runtime_servers[0].update(state='stopped',desired='stopped')
        return r.fulfill(json=dict(ok=True))
    if u.endswith('/developer/matchmaking/'+game):
        body=r.request.post_data_json
        queue_writes.append(body)
        assert set(body)=={'version','enabled'}, body
        if mode['queue_write']!=204:
            return r.fulfill(status=mode['queue_write'],body='')
        q=next((q for q in queues if q['version']==body['version']),None)
        if q is None:
            queues.append(dict(body, waiting=2, matched_count=5, average_wait_ms=1800))
        else:
            q['enabled']=body['enabled']
        return r.fulfill(status=204,body='')
    if u.endswith('/developer/services/'+game):
        body = r.request.post_data_json
        if not body:
            mode['reads'] += 1
        else:
            writes.append(body)
            if mode['write']!=200:
                return r.fulfill(status=mode['write'], body='not saved')
            assert body['revision']==config['revision']
            config['services'].update(body['services'])
            config['revision'] += 1
            if 'manifest' in body:
                config['manifest'] = body['manifest']
        return r.fulfill(json=config)
    if u.endswith('/id/usage'):
        if mode['usage']=='fail':
            return r.fulfill(status=503, body='temporarily unavailable')
        period = r.request.post_data_json['code']
        services = dict(versions=[], collections=[
                            dict(kind='cloud', collection='', records=2, bytes=96),
                            dict(kind='record', collection='inventory', records=1, bytes=48),
                            dict(kind='shared', collection='', records=1, bytes=25)],
                        joinablePublicSessionCount=1, achievements=10,
                        maxRecords=5, usageMonth=period, snapshotAt='2026-12-16T19:11:10Z', releases=samples, queues=queues)
        data = dict(Game=game, Environment=mode['environment'], Minutes=23 if period=='2023-02' else 12, AvgCCU=1,
                    Peak=3, Ingress=12000, Egress=21000, Calls=12, ComputeSeconds=0.1,
                    Stored=169, Reads=8, Writes=17, StorageBudget=500, Rooms=[
                        dict(Kind='session',Tag='arena',Mode='wasm',Version=0x10001,Started=True,Players=2,Reserved=3,Capacity=4,Public=True,Joinable=True),
                        dict(Kind='session',Mode='relay',Version=0x10001,Started=False,Players=1,Reserved=1,Capacity=2,Public=False,Joinable=False),
                        dict(Kind='world',Mode='wasm',Version=0x10000,Started=True,Players=3,Capacity=0)],
                    Errors=[dict(Kind='rpc',Reason='timeout',Version=0x10001,At='2026-12-16T18:10:00Z')],Services=services)
        if mode['usage']=='empty':
            data.update(Minutes=0,AvgCCU=0,Peak=0,Ingress=0,Egress=0,Calls=0,ComputeSeconds=0,Rooms=[],Errors=[])
            services.update(releases=[],versions=[],collections=[],queues=[])
        if mode['usage']=='hold':
            held.append((r, data))
            return
        return r.fulfill(json=dict(usage=[data]))
    r.fulfill(status=404, body='')


with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'), args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    p = browser.new_page(viewport=dict(width=390, height=900))
    p.set_default_timeout(5000)
    p.route('**/*', route)
    use_v1_catalog(p)
    p.on('pageerror', lambda e: errors.append(str(e)))
    p.goto(url)
    svc = p.locator('.services')
    settings = svc.locator('.match-options')
    switch = settings.get_by_role('switch')
    submit = settings.locator('button[type=submit]')
    refresh = svc.get_by_role('button',name='Refresh',exact=True)
    def tab(key):
        link=svc.locator(f'a[href="#{key}"]')
        link.click()
        expect(link).to_have_attribute("aria-current","page")
    def sdk():
        toggle=svc.locator('.svc-sdk-toggle')
        if toggle.get_attribute('aria-expanded')!='true':
            toggle.click()
    def section(name):
        svc.locator('.svc-runtime-tabs').get_by_role('button',name=name,exact=True).click()
    expect(svc.get_by_role('alert')).to_contain_text('Could not update live data')
    expect(svc.locator('.svc-sdk-toggle, [name=max_players]')).to_have_count(0)
    tab('runtime')
    sdk()
    switch.click()
    assert not writes
    expect(submit).to_be_enabled()
    submit.click()
    expect(settings.get_by_role('status')).to_contain_text('Saved')
    assert writes==[dict(revision=3,services=dict(runtime=True))]
    tab('matches')

    mode['usage']='hold'
    refresh.click()
    expect(refresh).to_be_disabled()
    expect(refresh.locator('[data-spin]')).to_have_count(1)
    assert held
    req,data=held.pop()
    req.fulfill(json=dict(usage=[data]))
    expect(svc.locator('.svc-time')).to_contain_text('19:11:10 UTC')
    expect(refresh).to_be_enabled()
    expect(svc.locator('.svc-live-sessions')).to_have_count(0)
    expect(svc.locator('input[type=month]')).to_have_count(0)
    mode['usage']='ok'
    auto=svc.locator('section').filter(has=p.get_by_role('heading',name='Automatic matchmaking',exact=True))
    queue=auto.get_by_role('switch',name='Accept new searches')
    expect(queue).not_to_be_checked()
    expect(svc.locator('.svc-sdk-toggle, [name=max_players], .svc-queue-more')).to_have_count(0)
    expect(auto.get_by_role('button')).to_have_count(0)
    expect(auto.get_by_role('spinbutton')).to_have_count(0)
    expect(svc.locator('.svc-queue-build select')).to_have_count(0)  # Only one eligible build.
    expect(svc.locator('.svc-build-pill')).to_have_text('1.0.1 · Development')
    queue.check()
    expect(auto).to_contain_text('5 rosters assembled')
    expect(auto).to_contain_text('2 waiting')
    assert queue_writes==[dict(version=0x10001,enabled=True)]
    assert writes==[dict(revision=3,services=dict(runtime=True))]
    mode['queue_write']=503
    queue.uncheck()
    expect(auto.get_by_role('alert')).to_contain_text('Could not update the queue')
    expect(queue).to_be_checked()  # A failed write must not stick.
    mode['queue_write']=204
    queue.uncheck()
    expect(auto.get_by_role('alert')).to_have_count(0)
    expect(queue).not_to_be_checked()
    expect(auto).to_contain_text('5 rosters assembled')
    assert queue_writes[-2:]==[dict(version=0x10001,enabled=False)]*2
    p.reload()
    expect(queue).not_to_be_checked()
    # Existing queues remain switchable and retain their counters even if a
    # build is no longer eligible to create a fresh queue.
    samples[2]['queue_eligible']=True
    refresh.click()
    picker=svc.locator('.svc-queue-build select')
    expect(picker.locator('option')).to_have_count(2)
    picker.select_option(str(0x10002))
    wait_for=p.expect_response('**/api/v1/id/usage')
    with wait_for:
        queue.check()
    samples[2]['queue_eligible']=False
    refresh.click()
    expect(picker).to_have_value(str(0x10002))
    expect(queue).to_be_checked()
    picker.select_option(str(0x10001))
    expect(queue).not_to_be_checked()
    tab('runtime')
    servers=svc.get_by_role('region',name='Servers')
    expect(servers.get_by_role('textbox',name='Instance key')).to_have_count(0)
    servers.get_by_role('button',name='Open templates').click()
    templates=svc.get_by_role('region',name='Templates')
    templates.get_by_role('button',name='New template').click()
    templates.get_by_role('textbox',name='Template').fill('sector')
    templates.get_by_role('checkbox',name='Start missing instances on request').check()
    templates.get_by_role('button',name='Save template').click()
    section('Servers')
    servers.get_by_role('button',name='Start server').click()
    servers.get_by_role('textbox',name='Instance key').fill('β/zone-2')
    servers.get_by_role('button',name='Start server').click()
    row=servers.locator('.svc-instance-row').filter(has_text='β/zone-2')
    expect(row).to_have_attribute('aria-pressed','true')
    expect(servers.get_by_role('region',name='Selected server')).to_contain_text('2 ms CPU')
    expect(servers.locator('.svc-server-events')).to_have_count(0)
    servers.get_by_role('button',name='Events',exact=True).click()
    expect(servers.locator('.svc-server-events')).to_contain_text('Started')
    servers.get_by_role('button',name='Stop',exact=True).click()
    expect(servers).to_contain_text('Stopped')
    assert [a['action'] for a in runtime_calls]==['configure','start','events','stop','events']
    section('Diagnostics')
    svc.get_by_text('Active sessions and network traffic',exact=True).click()
    live=svc.locator('.svc-live-sessions')
    expect(live.locator('.svc-session-list:visible li')).to_have_count(2)
    expect(live).to_contain_text('2 sessions')
    expect(live).to_contain_text('3 connected players')
    expect(live).to_contain_text('arena')
    expect(live).to_contain_text('2/4 connected · 1 open')
    expect(live.get_by_text('Persistent worlds',exact=False)).to_have_count(0)
    expect(live).not_to_contain_text('older API')

    svc.locator('input[type=month]').fill('2023-02')
    expect(svc.get_by_text('Player minutes',exact=True).locator('..').locator('dd')).to_have_text('23')
    # Runtime retains an independent draft; Matchmaking has no SDK editor.
    sdk()
    expect(switch).to_be_checked()
    switch.click()
    tab('matches')
    expect(svc.locator('.svc-sdk-toggle, .svc-draft')).to_have_count(0)
    tab('runtime')
    expect(switch).not_to_be_checked()
    settings.get_by_role('button',name='Cancel').click()
    expect(switch).to_be_checked()

    switch.click()
    mode['write']=503
    submit.click()
    expect(settings.get_by_role('alert')).to_contain_text('Change not saved')
    before=mode['reads']
    p.wait_for_timeout(4300)
    assert mode['reads']>before
    expect(settings.get_by_role('alert')).to_contain_text('Change not saved')
    mode['write']=409
    submit.click()
    config['revision']+=1
    expect(settings.get_by_role('alert')).to_contain_text('Settings changed elsewhere')
    expect(switch).not_to_be_checked()
    expect(submit).to_be_disabled()
    settings.get_by_role('button',name='Discard and reload').click()
    expect(switch).to_be_checked()
    mode['write']=200

    switch.click()
    mode['nick']='AnotherOwner'
    p.reload()
    sdk()
    expect(switch).to_be_checked()
    mode['nick']='Sample'
    p.reload()
    sdk()
    expect(switch).not_to_be_checked()
    settings.get_by_role('button',name='Cancel').click()
    section('Diagnostics')
    expect(svc.locator('.svc-version').first).to_contain_text('RPC unknown')
    expect(svc.locator('.svc-version').nth(1)).to_contain_text('RPC requires a Sessions policy')
    expect(svc.locator('.svc-version').last).to_contain_text('WASM module missing')
    expect(svc.get_by_text('Recent errors',exact=True).locator('..')).to_have_attribute('open','')
    expect(svc.get_by_text('Execution timed out',exact=True)).to_be_visible()
    expect(svc.locator('.svc-usage')).to_contain_text('WASM calls')
    expect(svc.locator('.svc-usage')).not_to_contain_text('Inbound')
    svc.get_by_text('Server state',exact=True).click()
    expect(svc.get_by_text('25 B',exact=True)).to_be_visible()
    assert svc.get_by_text('96 B',exact=True).count()==0

    # An obsolete stored toggle cannot bleed into separate SDK drafts.
    old=config['revision']
    p.evaluate("([key,rev])=>sessionStorage.setItem(key,JSON.stringify({revision:rev,flags:{storage:false,matches:true,runtime:false},policy:{sessions:{max_players:19}}}))",
               ['arclet:services:v1:Sample:'+game,old])
    p.reload()
    sdk()
    expect(settings.locator('.svc-dirty')).to_have_text('Unsaved: Runtime')
    submit.click()
    expect(settings.get_by_role('status')).to_contain_text('Saved')
    assert writes[-1]['services']==dict(runtime=False)

    samples[0].update(rpc=True,development_build_sha512='a'*128)
    p.reload()
    section('Diagnostics')
    expect(svc.get_by_role('button',name='Check RPC',exact=True)).to_have_count(0)
    mode['environment']='Development'
    p.reload()
    section('Diagnostics')
    svc.get_by_role('button',name='Check RPC',exact=True).click()
    expect(svc.get_by_role('status')).to_contain_text('No game state was read or saved.')
    assert len(probes)==1
    samples[0]['development_build_sha512']=''
    p.reload()
    section('Diagnostics')
    expect(svc.get_by_role('button',name='Check RPC',exact=True)).to_have_count(0)
    samples[0]['development_build_sha512']='a'*128
    saved_samples=list(samples)
    samples[:]=[]
    tab('matches')
    refresh.click()
    expect(svc.get_by_role('heading',name='No eligible builds')).to_be_visible()
    expect(svc.get_by_role('link',name='Open builds')).to_have_attribute('href','?view=builds#service-test-builds')
    samples[:]=saved_samples
    for locale in ('en','uk'):
        mode['environment']='Development' if locale=='uk' else 'Production'
        p.evaluate("lang=>localStorage.setItem('arclet-language',lang)", locale)
        p.goto(url+'#matches')
        p.reload()
        expect(svc.locator('.env')).to_have_text(mode['environment'])
        for width in (320,390,1280):
            p.set_viewport_size(dict(width=width,height=920))
            for key in ('runtime','matches'):
                tab(key)
                assert p.evaluate("document.documentElement.scrollWidth <= innerWidth"), (locale,width,key)
                if key=='runtime':
                    for panel in (('Servers','Templates','Diagnostics') if locale=='en' else ('Сервери','Шаблони','Діагностика')):
                        section(panel)
                        assert p.evaluate("document.documentElement.scrollWidth <= innerWidth"),(locale,width,panel)
                else:
                    expect(svc.locator('.svc-live-sessions, .svc-usage, input[type=month]')).to_have_count(0)
                if width in (390,1280) and os.getenv('ARCLET_SCREENSHOTS'):
                    svc.screenshot(path=f'/tmp/services-next-{key}-{locale}-{width}.png')

    config.update(revision=30,services={},manifest={})
    p.evaluate("localStorage.setItem('arclet-language','en')")
    p.reload()
    tab('runtime')
    sdk()
    switch.click()
    submit.click()
    expect(settings.get_by_role('status')).to_contain_text('Saved')
    assert writes[-1]==dict(revision=30,services=dict(runtime=True))
    # Guard the full-width rows and the exact positions of their header columns.
    svc.locator('.svc-sdk-toggle').click()
    section('Servers')
    for width in (320,390,1280):
        p.set_viewport_size(dict(width=width,height=920))
        header_box=svc.locator('.svc-cols').bounding_box()
        row_box=svc.locator('.svc-instance-row').first.bounding_box()
        assert header_box and row_box and abs(header_box['width']-row_box['width'])<2,(width,header_box,row_box)
        headings=svc.locator('.svc-cols > span')
        cells=svc.locator('.svc-instance-row').first.locator(':scope > *')
        for col in range(4):
            assert abs(headings.nth(col).bounding_box()['x']-cells.nth(col).bounding_box()['x'])<2,(width,col)
        assert svc.locator('.svc-live-refresh').bounding_box()['height']<=38
        assert p.evaluate("document.documentElement.scrollWidth <= innerWidth")
    # A fresh project offers a real build/template path, never simulated metrics.
    mode['usage']='empty'
    runtime_templates.clear()
    runtime_servers.clear()
    p.goto(url+'#matches')
    expect(refresh).to_be_enabled()
    refresh.click()
    expect(svc.get_by_role('heading',name='No eligible builds')).to_be_visible()
    svc.locator('a[href="#runtime"]').click()
    section('Servers')
    expect(svc.get_by_role('heading',name='No servers')).to_be_visible()
    svc.get_by_role('button',name='Open templates').click()
    expect(svc.get_by_role('heading',name='No eligible WASM builds')).to_be_visible()
    section('Diagnostics')
    expect(svc.get_by_role('heading',name='No data yet')).to_be_visible()
    expect(svc.locator('.svc-stats')).to_have_count(0)
    expect(svc.locator('input[type=month]')).to_be_visible()
    assert not errors,errors
    browser.close()
    print('ok  Runtime and Matchmaking: independent drafts, live sessions, scoped usage, readiness and EN/UK mobile/desktop')
