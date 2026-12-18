"""Run after (cd web && npm run build); intercept every request, including catalog."""
import os
import re
from datetime import datetime, timedelta, timezone
from urllib.parse import parse_qs, urlparse
from pathlib import Path
from catalog_browser_fixture import use_v1_catalog
from playwright.sync_api import Error as BrowserError, expect, sync_playwright

base = 'http://127.0.0.1:8787'
game = 'orbital-garden'
url = base + '/developer/games/' + game + '/?view=services'
web = Path(__file__).resolve().parents[1] / 'web'
project = dict(game=game, title='Orbital Garden', owned=True)
config = dict(revision=3, services=dict(matches=False, storage=True),
              manifest=dict(version='1.0.1', server='server/demo.cpp',
                            sessions=dict(max_players=4, relay=True, wasm=True, player_create=True)),
              listing=dict(name={}, description={}, assets={}))
# These represent distinct scoped datasets. The owner may have a local
# registration alongside the Store release, but its version is not a Store row.
store_samples = [
    dict(version=0x10001, kind='sessions', stage='production', registered=True, published=True, queue_eligible=True,
         wasm=True, wasm_registered=True, rpc=None, capacity=4, player_create=True, relay=True),
    dict(version=0x10000, kind='unconfigured', stage='production', registered=True, published=True,
         wasm=True, wasm_registered=True, rpc=True, capacity=8, player_create=True, relay=False),
    dict(version=0x10002, kind='sessions', stage='unregistered', registered=False, published=True,
         wasm=True, wasm_registered=False, rpc=None, capacity=4, player_create=False, relay=True),
]
dev_build = dict(version=0x40003, kind='sessions', stage='development', registered=True, published=False,
                 wasm=True, wasm_registered=True, rpc=True, capacity=4, player_create=True, relay=True,
                 development_build_sha512='a'*128)
mode = dict(usage='fail', queue_write=204, write=200, reads=0, nick='Sample', environment='Production', worker_ready=True)
held, writes, errors, probes, queue_writes = [], [], [], [], []
queues, cloud_calls = [], []
runtime_templates, runtime_servers, runtime_calls, runtime_held = [], [], [], []
shared_templates=[dict(template='shared-test',version=0x40003,seats=4,limit=1)]
shared_servers=[dict(id=13,key='test-sector',template='shared-test',version=0x40003,
                     desired='running',state='ready',generation=1,players=1,seats=4,cpuMillis=5)]
remote_runtime='https://development.arclet.example/developer/games/'+game+'/?view=services#runtime'

analytics_status = dict(mode='ok', hold=None)
analytics_calls, analytics_requests = [], []

def analytics_fixture(version,window):
    now=datetime.now(timezone.utc)
    start=now.replace(minute=0,second=0,microsecond=0) if window=='24h' else now.replace(hour=0,minute=0,second=0,microsecond=0)
    step=timedelta(hours=1) if window=='24h' else timedelta(days=1)
    stamp=lambda at: at.isoformat().replace('+00:00','Z')
    if version==0x10002:
        if analytics_status['mode']=='zero_matches':
            return dict(environment='production',available=True,window=window,coverage_start=stamp(start-step),matched=0,cancelled=5,expired=0,p90_wait_ms=None,
                        buckets=[dict(start=stamp(start),matched=0,cancelled=5,expired=0)])
        return dict(environment='production',available=True,window=window,coverage_start=None,matched=0,cancelled=0,expired=0,p90_wait_ms=None,buckets=[])
    if window=='24h':
        return dict(environment='production',available=True,window=window,coverage_start=stamp(start-7*step+timedelta(minutes=30)),
                    matched=18,cancelled=1,expired=2,p90_wait_ms=9600,
                    buckets=[dict(start=stamp(start-7*step),matched=3,cancelled=1,expired=0),
                             dict(start=stamp(start-step),matched=11,cancelled=0,expired=1),
                             dict(start=stamp(start),matched=4,cancelled=0,expired=1)])
    return dict(environment='production',available=True,window=window,coverage_start=stamp(start-10*step),matched=34,cancelled=3,expired=3,p90_wait_ms=11500,
                buckets=[dict(start=stamp(start-5*step),matched=20,cancelled=0,expired=0),
                         dict(start=stamp(start-step),matched=14,cancelled=3,expired=3)])



def route(r):
    u = r.request.url
    if u.startswith(base + '/developer/'):
        return r.fulfill(path=web/'index.html')
    if u in (base+'/id/app.js', base+'/id/app.css'):
        return r.fulfill(path=web/'dist'/u.split('/')[-1])
    if u.endswith('/id/cloud-data-console'):
        assert mode['environment']=='Development'
        return r.fulfill(json=dict(game=game,environment='development',builds=[],collections=[],collectionLimit=8))
    if '/api/v1/developer/cloud-data/' in u:
        body=r.request.post_data_json
        env, action=body['environment'],body['action']
        assert env in ('testers','production','development')
        cloud_calls.append(body)
        if action=='status':
            kind=body.get('kind','database')
            return r.fulfill(json=dict(game=game,environment=env,kind=kind,enabled=True,collectionLimit=8,
                collections=[dict(name='inventory',items=1,itemLimit=64,bytes=64,shared=False,rulesRevision=0)]))
        if action=='list':
            files=[] if r.request.headers.get('arclet-console-files')=='1' else [dict(key='loadout',size=11,revision='1')]
            return r.fulfill(json=dict(files=files))
        if action=='download':
            assert body['key']=='loadout'
            return r.fulfill(json=dict(documentText='{"flag":true}',revision='1'))
        if action=='upload':
            assert body['document']=={'flag':False}
            return r.fulfill(json=dict(revision='2'))
        assert False, body
    if urlparse(u).path.endswith('/developer/achievement-drafts/'+game):
        assert parse_qs(urlparse(u).query)=={'environment':['development']}
        return r.fulfill(json=dict(declarations=[dict(id='arrival',title='First arrival',goal=1)],drafts=[]))
    if urlparse(u).path.endswith('/developer/achievement-publication/'+game):
        assert parse_qs(urlparse(u).query)=={'environment':['production']}
        return r.fulfill(status=404)
    if u.endswith('/id/me'):
        return r.fulfill(json={'nick':mode['nick']})
    if u.endswith('/id/developer'):
        body = r.request.post_data_json
        if body['action']=='probeRuntime':
            assert mode['environment']=='Development'
            assert body==dict(action='probeRuntime',game=game,version=dev_build['version'],code='a'*128)
            probes.append(body)
            return r.fulfill(json={'code':'ok'})
        assert body['action'] in ('list', 'get'), body
        data = [project] if body['action']=='list' else dict(project, assets={}, builds=[], submissions=[], testers=[])
        return r.fulfill(json=dict(developer=data))
    if u.endswith('/developer/runtime/'+game):
        body=r.request.post_data_json.copy()
        realm=body.pop('environment')
        action=body['action']
        deployment=mode['environment']
        if deployment=='Development' and realm in ('development','testers'):
            assert action in ('list','events'), body
            if action=='events':
                assert body['id']==13
                return r.fulfill(json=dict(environment=realm,deployment=deployment,available=True,readOnly=True,shared=True,
                    events=[dict(event='started',at='2026-12-19T13:45:00Z')]))
            return r.fulfill(json=dict(environment=realm,deployment=deployment,available=True,readOnly=True,shared=True,
                workerReady=True,templates=shared_templates,instances=shared_servers))
        if deployment!='Production' or realm!='production':
            assert action in ('list','events'), body
            return r.fulfill(json=dict(environment=realm,deployment=deployment,available=False,reason='other-deployment',
                consoleUrl=mode.get('runtime_url',remote_runtime),workerReady=False,templates=[],instances=[],events=[]))
        if action=='list':
            value=dict(workerReady=mode['worker_ready'],environment=realm,deployment=deployment,available=True,templates=[dict(t,manageable=t['template']!='catalog-only') for t in runtime_templates],
                       instances=[dict(i,manageable=i['template']!='catalog-only') for i in runtime_servers])
            if mode.get('hold_runtime'):
                runtime_held.append((r,value))
                return
            return r.fulfill(json=value)
        runtime_calls.append(body)
        if action=='configure':
            runtime_templates[:]=[t for t in runtime_templates if t['template']!=body['spec']['template']]+[body['spec']]
        if action=='start':
            runtime_servers[:]=[dict(id=13,key=body['key'],template=body['template'],version=0x10001,
                                    desired='running',state='ready',generation=1,players=0,seats=4,cpuMillis=2)]
        if action=='events':
            return r.fulfill(json=dict(available=True,environment='production',deployment='Production',events=[dict(event='started',at='2026-12-18T13:45:00Z')]))
        if action=='stop':
            runtime_servers[0].update(state='stopped',desired='stopped')
        return r.fulfill(json=dict(ok=True))
    if urlparse(u).path.endswith('/developer/matchmaking/'+game+'/analytics'):
        assert r.request.method=='GET'
        args=parse_qs(urlparse(u).query)
        window=args['window'][0]
        version=int(args['version'][0])
        assert args['environment']==['production']
        assert window in ('24h','7d') and version in (0x10001,0x10002)
        analytics_calls.append((version,window))
        fixture=analytics_fixture(version,window)
        if analytics_status['hold']==(version,window):
            analytics_requests.append((r,fixture))
            return
        return r.fulfill(json=fixture) if analytics_status['mode']!='error' else r.fulfill(status=503,body='')
    if u.endswith('/developer/matchmaking/'+game):
        body=r.request.post_data_json
        assert body.pop('environment')=='production'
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
        body=r.request.post_data_json
        realm=body.get('environment')
        if 'code' not in body:
            assert realm=='production'
            # Bootstrap may read only physical host identity, not this sentinel.
            return r.fulfill(json=dict(usage=[dict(Environment=mode['environment'],Realm=realm,Services={'achievements':999})]))
        assert realm in ('production','testers','development')
        if mode['usage']=='fail':
            return r.fulfill(status=503, body='temporarily unavailable')
        period=body['code']
        production=realm=='production' and mode['environment']=='Production'
        dev_host=mode['environment']=='Development'
        isolated='not-separated' if dev_host else 'other-deployment'
        scope=dict(matchmaking='available' if production else isolated,
                   runtime='available' if production else isolated,
                   diagnostics='available' if production else isolated,
                   achievements={'production':'store','testers':'test-builds','development':'drafts'}[realm],
                   achievementProgress='not-separated',rpcProbe=dev_host and realm=='development')
        services = dict(scope=scope,versions=[], collections=[
                            dict(kind='cloud', collection='', records=2, bytes=96),
                            dict(kind='record', collection='inventory', records=1, bytes=48),
                            dict(kind='shared', collection='', records=1, bytes=25)],
                        joinablePublicSessionCount=1, achievements=10,
                        maxRecords=5, usageMonth=period, snapshotAt='2026-12-16T19:11:10Z', releases=store_samples, queues=queues)
        data = dict(Game=game, Environment=mode['environment'], Realm=realm, Minutes=23 if period=='2023-02' else 12, AvgCCU=1,
                    Peak=3, Ingress=12000, Egress=21000, Calls=12, ComputeSeconds=0.1,
                    Stored=169, Reads=8, Writes=17, StorageBudget=500, Rooms=[
                        dict(Kind='session',Tag='arena',Mode='wasm',Version=0x10001,Started=True,Players=2,Reserved=3,Capacity=4,Public=True,Joinable=True),
                        dict(Kind='session',Mode='relay',Version=0x10001,Started=False,Players=1,Reserved=1,Capacity=2,Public=False,Joinable=False),
],
                    Errors=[dict(Kind='rpc',Reason='timeout',Version=0x10001,At='2026-12-16T18:10:00Z')],Services=services)
        if not production:
            data.update(Calls=None,ComputeSeconds=None,Minutes=None,AvgCCU=None,Peak=None,Ingress=None,Egress=None,Rooms=[],Errors=[])
            services.update(queues=[],collections=[],releases=[dev_build] if dev_host and realm=='development' else [])
        if realm=='testers':
            services['testAchievementBuilds']=[
                dict(version=0x10009,build_sha512='a'*128,declarations=[dict(id='tester-only',title='Tester only',goal=5)]),
                dict(version=0x10010,build_sha512='b'*128,declarations=None),
                dict(version=0x10011,build_sha512='c'*128,declarations=[]),
            ]
        if mode['usage']=='empty':
            data.update(Minutes=0,AvgCCU=0,Peak=0,Ingress=0,Egress=0,Calls=0,ComputeSeconds=0,Rooms=[],Errors=[])
            services.update(releases=[],versions=[],collections=[],queues=[])
        if mode.get('wrong_realm')==realm:
            data['Realm']='development' if realm=='production' else 'production'
        if mode['usage']=='hold' or mode.get('hold_realm')==realm:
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
    refresh = svc.get_by_role('button',name='Refresh',exact=True)
    def tab(key):
        link=svc.locator(f'a[href="#{key}"]')
        link.click()
        expect(link).to_have_attribute("aria-current","page")
    def section(name):
        svc.locator('.svc-runtime-tabs').get_by_role('button',name=name,exact=True).click()
    global_env=svc.get_by_role('combobox',name='Services environment',exact=True)
    expect(global_env).to_contain_text('Production (Store)')
    def choose_env(label):
        global_env.click()
        p.get_by_role('listbox',name='Services environment').get_by_role('option',name=label,exact=True).click()
        expect(global_env).to_contain_text(label)
        expect(global_env).to_be_focused()
    expect(svc.get_by_role('alert')).to_contain_text('Could not update live data')
    expect(svc.locator('.svc-sdk-toggle, [name=max_players]')).to_have_count(0)
    tab('runtime')
    expect(svc.get_by_role('link',name='Docs',exact=True)).to_have_attribute('href',
        'https://ostapyrih.github.io/Arclet-Docs/matchmaking/#runtime-instances')
    expect(svc.locator('.svc-sdk-toggle, .svc-draft, #service-sdk-settings')).to_have_count(0)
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
    auto=svc.locator('.svc-queue-card')
    queue=auto.get_by_role('switch',name='Accept new searches')
    expect(queue).not_to_be_checked()
    expect(svc.locator('.svc-sdk-toggle, [name=max_players], .svc-queue-more')).to_have_count(0)
    expect(auto.get_by_role('button')).to_have_count(0)
    expect(auto.get_by_role('spinbutton')).to_have_count(0)
    expect(svc.locator('.svc-queue-build .arc-dropdown')).to_have_count(0)  # Only one eligible build.
    expect(svc.locator('.svc-build-pill')).to_have_text('1.0.1 · Store')
    queue.check()
    expect(auto.locator('dl > div').nth(1).locator('dd')).to_contain_text('5')
    expect(auto.locator('dl > div').first.locator('dd')).to_contain_text('2')
    assert queue_writes==[dict(version=0x10001,enabled=True)]
    assert not writes
    mode['queue_write']=503
    queue.uncheck()
    expect(auto.get_by_role('alert')).to_contain_text('Could not update the queue')
    expect(queue).to_be_checked()  # A failed write must not stick.
    mode['queue_write']=204
    queue.uncheck()
    expect(auto.get_by_role('alert')).to_have_count(0)
    expect(queue).not_to_be_checked()
    expect(auto.locator('dl > div').nth(1).locator('dd')).to_contain_text('5')
    assert queue_writes[-2:]==[dict(version=0x10001,enabled=False)]*2
    p.reload()
    expect(queue).not_to_be_checked()
    # Existing queues remain switchable and retain their counters even if a
    # build is no longer eligible to create a fresh queue.
    store_samples[2].update(stage='production',registered=True,queue_eligible=True)
    refresh.click()
    picker=svc.get_by_role('combobox',name='Build',exact=True)
    expect(picker).to_be_visible()
    picker.focus()
    picker.press('Enter')
    scoped_options=p.get_by_role('listbox',name='Build').get_by_role('option')
    expect(scoped_options).to_have_text(['1.0.1 · Store','1.0.2 · Store'])
    expect(scoped_options.filter(has_text='4.0.3')).to_have_count(0)
    picker.press('Escape')
    expect(picker).to_be_focused()
    expect(picker).to_have_attribute('aria-expanded','false')
    picker.press('Enter')
    picker.press('ArrowDown')
    picker.press('Enter')
    expect(picker).to_contain_text('1.0.2')
    expect(picker).to_be_focused()
    wait_for=p.expect_response('**/api/v1/id/usage')
    with wait_for:
        queue.check()
    store_samples[2]['queue_eligible']=False
    refresh.click()
    expect(picker).to_contain_text('1.0.2')
    expect(queue).to_be_checked()
    picker.click()
    p.get_by_role('listbox',name='Build').get_by_role('option',name='1.0.1',exact=False).click()
    expect(queue).not_to_be_checked()
    quality=svc.get_by_role('region',name='Matchmaking quality')
    expect(quality.get_by_text('86%',exact=False)).to_be_visible()
    expect(quality.get_by_text('18 of 21 completed searches')).to_be_visible()
    expect(quality.get_by_text('9.6 s',exact=False)).to_be_visible()
    expect(quality.get_by_text('Tracking from',exact=False)).to_be_visible()
    # Sparse actual buckets + a bounded region indicating missing tracking.
    expect(quality.locator('svg > rect')).to_have_count(7)
    assert 60 < float(quality.locator('svg > rect').first.get_attribute('width')) < 80
    quality.get_by_text('View data',exact=True).click()
    expect(quality.locator('tbody tr')).to_have_count(3)

    # Failure while refreshing the same build and range retains its last chart.
    analytics_status['mode']='error'
    refresh.click()
    expect(quality.get_by_role('alert')).to_contain_text('Showing the last loaded results')
    expect(quality.get_by_text('86%',exact=False)).to_be_visible()
    assert analytics_calls[-1]==(0x10001,'24h')
    # A range that has never been loaded must not show the old results.
    quality.get_by_role('button',name='7 days').click()
    expect(quality.get_by_role('alert')).to_contain_text('Could not load')
    expect(quality.get_by_text('86%',exact=False)).to_have_count(0)
    analytics_status['mode']='ok'
    refresh.click()
    expect(quality.get_by_text('85%',exact=False)).to_be_visible()
    expect(quality.get_by_text('11.5 s',exact=False)).to_be_visible()
    expect(quality.get_by_text('Tracking from',exact=False)).to_have_count(0)
    expect(auto.locator('dl > div').first.locator('dd')).to_contain_text('2')
    expect(auto.locator('dl > div').nth(1).locator('dd')).to_contain_text('5')

    # Changing build aborts a pending refresh; its older response must not
    # appear after a newer build's result, even if the server responds last.
    analytics_status['hold']=(0x10001,'7d')
    refresh.click()
    expect(quality.get_by_role('status')).to_contain_text('Loading analytics')
    assert analytics_requests
    old,late=analytics_requests.pop()
    picker.click()
    p.get_by_role('listbox',name='Build').get_by_role('option',name='1.0.2',exact=False).click()
    expect(quality.get_by_text('Search analytics have not started for this build.')).to_be_visible()
    expect(quality.locator('svg')).to_have_count(0)
    expect(quality.get_by_text('85%',exact=False)).to_have_count(0)
    try: old.fulfill(json=late)
    except BrowserError: pass  # The request was aborted.
    expect(quality.get_by_text('Search analytics have not started for this build.')).to_be_visible()
    analytics_status.update(mode='zero_matches',hold=None)
    refresh.click()
    expect(quality.get_by_text('0%',exact=False)).to_be_visible()
    expect(quality.get_by_text('0 of 5 completed searches')).to_be_visible()
    expect(quality.get_by_text('No matched wait times in this period')).to_be_visible()
    expect(quality.get_by_text('Search analytics have not started for this build.')).to_have_count(0)
    picker.click()
    p.get_by_role('listbox',name='Build').get_by_role('option',name='1.0.1',exact=False).click()
    expect(quality.get_by_text('85%',exact=False)).to_be_visible()
    analytics_status['mode']='ok'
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
    section('Diagnostics')
    expect(svc.locator('.svc-version').first).to_contain_text('RPC unknown')
    expect(svc.locator('.svc-version').filter(has_text='4.0.3')).to_have_count(0)
    expect(svc.locator('.svc-version').filter(has_text='Development')).to_have_count(0)
    expect(svc.locator('.svc-version').nth(1)).to_contain_text('RPC requires a Sessions policy')
    expect(svc.locator('.svc-version').last).to_contain_text('WASM module missing')
    expect(svc.get_by_text('Recent errors',exact=True).locator('..')).to_have_attribute('open','')
    expect(svc.get_by_text('Execution timed out',exact=True)).to_be_visible()
    expect(svc.locator('.svc-usage')).to_contain_text('WASM calls')
    expect(svc.locator('.svc-usage')).not_to_contain_text('Inbound')
    svc.get_by_text('Server state',exact=True).click()
    expect(svc.get_by_text('25 B',exact=True)).to_be_visible()
    assert svc.get_by_text('96 B',exact=True).count()==0

    # Obsolete drafts aren't displayed or applied on Runtime.
    p.evaluate("([key,rev])=>sessionStorage.setItem(key,JSON.stringify({revision:rev,flags:{runtime:true}}))",
               ['arclet:services:v1:Sample:'+game,config['revision']])
    p.reload()
    expect(svc.locator('.svc-sdk-toggle, .svc-draft, #service-sdk-settings')).to_have_count(0)
    assert not writes

    p.reload()
    section('Diagnostics')
    expect(svc.get_by_role('button',name='Check RPC',exact=True)).to_have_count(0)
    mode['environment']='Development'
    p.reload()
    section('Diagnostics')
    expect(svc.locator('.svc-version')).to_contain_text('v4.0.3 · Development')
    expect(svc.locator('.svc-version').filter(has_text='· Store')).to_have_count(0)
    svc.get_by_role('button',name='Check RPC',exact=True).click()
    expect(svc.get_by_role('status')).to_contain_text('No game state was read or saved.')
    assert len(probes)==1
    dev_build['development_build_sha512']=''
    p.reload()
    section('Diagnostics')
    expect(svc.get_by_role('button',name='Check RPC',exact=True)).to_have_count(0)
    dev_build['development_build_sha512']='a'*128
    saved_samples=list(store_samples)
    mode['environment']='Production'
    p.reload()
    store_samples[:]=[]
    tab('matches')
    refresh.click()
    expect(svc.get_by_role('heading',name='No eligible builds')).to_be_visible()
    expect(svc.get_by_role('link',name='Open builds')).to_have_attribute('href','?view=builds#service-test-builds')
    store_samples[:]=saved_samples
    queues[0].update(enabled=True,waiting=2,matched_count=42,average_wait_ms=4200)
    docs={
        'matches':('matchmaking/#automatic-matchmaking','uk/matchmaking/#автоматичний-підбір'),
        'runtime':('matchmaking/#runtime-instances','uk/matchmaking/#runtime-інстанси'),
        'awards':('sdk-api/#online-and-local-boundaries','uk/sdk-api/#межі-мережі-й-локальних-функцій'),
        'cloud-data':('cloud-database/','uk/cloud-database/'),
        'cloud-storage':('cloud-files/','uk/cloud-files/'),
    }
    for locale in ('en','uk'):
        mode['environment']='Production'
        p.evaluate("lang=>localStorage.setItem('arclet-language',lang)", locale)
        p.goto(url+'#matches')
        p.reload()
        expect(svc.locator('.svc-realm')).to_contain_text('Production (Store)')
        menu=svc.locator('.svc-menu')
        menu.evaluate("(el)=>el.dataset.testIdentity='one'")
        for width in (320,390,1280):
            p.set_viewport_size(dict(width=width,height=920))
            menu_style=menu.evaluate("(el)=>[getComputedStyle(el).flexDirection,getComputedStyle(el).borderRightWidth]")
            for index,(key,urls) in enumerate(docs.items()):
                tab(key)
                expect(menu).to_have_attribute('data-test-identity','one')
                expect(menu.locator('a')).to_have_count(5)
                expect(menu.locator('[aria-current=page]')).to_have_attribute('href','#'+key)
                assert menu.evaluate("(el)=>[getComputedStyle(el).flexDirection,getComputedStyle(el).borderRightWidth]")==menu_style
                expect(svc.get_by_role('link',name='Docs' if locale=='en' else 'Документація',exact=True)).to_have_attribute(
                    'href','https://ostapyrih.github.io/Arclet-Docs/'+urls[locale=='uk'])
                if key=='runtime':
                    expect(svc.locator('.svc-sdk-toggle, .svc-draft, #service-sdk-settings')).to_have_count(0)
                    for panel in (('Servers','Templates','Diagnostics') if locale=='en' else ('Сервери','Шаблони','Діагностика')):
                        section(panel)
                        assert p.evaluate("document.documentElement.scrollWidth <= innerWidth"),(locale,width,panel)
                elif key=='matches':
                    expect(svc.locator('.svc-live-sessions, .svc-usage, input[type=month]')).to_have_count(0)
                    expect(svc.locator('.svc-queue-build')).to_contain_text('1.0.1 · Store')
                    expect(svc.locator('.svc-queue-build')).not_to_contain_text('Development')
                elif key.startswith('cloud-'):
                    expect(svc.locator('.cd-filecollection')).to_contain_text('inventory')
                    env=svc.locator('.svc-realm')
                    expect(svc.locator('.cd-root').get_by_role('combobox')).to_have_count(0)
                    env.click()
                    expect(p.get_by_role('listbox').get_by_role('option')).to_have_count(3)
                    bounds=p.get_by_role('listbox').bounding_box()
                    assert bounds['x']>=0 and bounds['x']+bounds['width']<=width
                    env.press('Escape')
                expect(svc.get_by_role('alert')).to_have_count(0)
                assert p.evaluate("document.documentElement.scrollWidth <= innerWidth"),(locale,width,key)
                if width in (390,1280) and os.getenv('ARCLET_SCREENSHOTS'):
                    svc.screenshot(path=Path(os.environ['ARCLET_SCREENSHOTS'])/f'{key}-{locale}-{width}.png')
                    if key=='matches':
                        range_label='Analytics period' if locale=='en' else 'Період аналітики'
                        buttons=svc.get_by_role('group',name=range_label)
                        buttons.get_by_role('button',name='7 days' if locale=='en' else '7 днів').click()
                        expect(svc.locator('.svc-match-chart h4')).to_contain_text('7')
                        svc.screenshot(path=Path(os.environ['ARCLET_SCREENSHOTS'])/f'matches-7d-{locale}-{width}.png')
                        buttons.get_by_role('button',name='24 h' if locale=='en' else '24 год').click()
                        expect(svc.locator('.svc-match-chart h4')).to_contain_text('24')

    # The same control stays mounted and changes all five pages; test a held
    # Production usage response arriving after switching to Testers.
    p.evaluate("localStorage.setItem('arclet-language','en')")
    p.reload()
    tab('matches')
    expect(svc.locator('.svc-queue-card')).to_be_visible()
    mode['wrong_realm']='production'
    refresh.click()
    expect(svc.get_by_role('alert')).to_contain_text('Could not update live data')
    expect(svc.locator('.svc-queue-card')).to_have_count(0)
    mode.pop('wrong_realm')
    refresh.click()
    expect(svc.locator('.svc-queue-card')).to_be_visible()
    mode['hold_realm']='production'
    with p.expect_request('**/api/v1/id/usage'):
        refresh.click()
    expect(refresh).to_be_disabled()
    choose_env('Testers')
    expect(svc.get_by_role('heading',name='Unavailable in this environment')).to_be_visible()
    assert held
    old,previous=held.pop()
    try: old.fulfill(json=dict(usage=[previous]))
    except BrowserError: pass
    mode.pop('hold_realm')
    expect(svc.locator('.svc-queue-card')).to_have_count(0)
    tab('runtime')
    section('Servers')
    expect(svc.get_by_text('Development and Testers share a separate Runtime worker.',exact=False)).to_be_visible()
    expect(svc.get_by_role('link',name='Open Runtime on the other deployment')).to_have_attribute('href',remote_runtime)
    expect(svc.locator('.svc-instance-row')).to_have_count(0)
    tab('awards')
    expect(svc.get_by_text('Tester only')).to_be_visible()
    expect(svc.get_by_text('This build has no saved achievement declarations.')).to_be_visible()
    expect(svc.get_by_text('No achievements declared in this build.')).to_be_visible()
    expect(svc.locator('.award-store,.award-work')).to_have_count(0)
    tab('cloud-data')
    expect(svc.locator('.cd-filecollection')).to_contain_text('inventory')
    assert dict(environment='testers',action='status') in cloud_calls
    tab('cloud-storage')
    expect(svc.locator('.cd-filecollection')).to_contain_text('inventory')
    assert dict(environment='testers',kind='files',action='status') in cloud_calls
    p.reload()
    expect(global_env).to_contain_text('Testers')
    tab('cloud-data')
    choose_env('Production (Store)')
    expect(svc.locator('.cd-filecollection')).to_contain_text('inventory')
    assert dict(environment='production',action='status') in cloud_calls
    svc.get_by_role('button',name='loadout',exact=False).click()
    field=svc.get_by_role('combobox',name='Field type',exact=True)
    expect(field).to_contain_text('Boolean')
    field.press('Enter')
    field.press('Escape')
    expect(field).to_be_focused()
    value=svc.get_by_role('combobox',name='Field value',exact=True)
    value.click()
    p.get_by_role('listbox').get_by_role('option',name='false',exact=True).click()
    expect(value).to_contain_text('false')
    with p.expect_response('**/api/v1/developer/cloud-data/'+game):
        svc.get_by_role('button',name='Save document',exact=True).click()
    expect(svc.get_by_role('button',name='Save document',exact=True)).to_be_disabled()
    assert any(body.get('document')=={'flag':False} for body in cloud_calls)
    tab('cloud-storage')
    choose_env('Development')
    expect(svc.locator('.cd-filecollection')).to_contain_text('inventory')
    assert dict(environment='development',kind='files',action='status') in cloud_calls
    tab('awards')
    expect(svc.locator('.award-work')).to_be_visible()
    expect(svc.locator('.award-store')).to_have_count(0)
    tab('runtime')
    section('Diagnostics')
    expect(svc.get_by_role('heading',name='Unavailable in this environment')).to_be_visible()
    expect(svc.locator('.svc-usage,.svc-live-sessions')).to_have_count(0)
    expect(svc.get_by_role('button',name='Check RPC',exact=True)).to_have_count(0)
    choose_env('Production (Store)')

    tab('runtime')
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
    prior_templates=runtime_templates[:]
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
    # Runtime dropdowns use real signed WASM choices and pass the chosen
    # packed build and template key to the unchanged action contracts.
    mode['usage']='ok'
    runtime_templates[:]=prior_templates
    store_samples.append(dict(store_samples[0],version=0x10003,capacity=6))
    tab('runtime')
    refresh.click()
    section('Templates')
    templates.get_by_role('button',name='New template').click()
    build=templates.get_by_role('combobox',name='Build',exact=True)
    build.click()
    p.get_by_role('listbox').get_by_role('option',name='v1.0.3',exact=True).click()
    expect(templates.get_by_role('spinbutton',name='Seats',exact=True)).to_have_value('6')
    templates.get_by_role('textbox',name='Template').fill('outpost')
    templates.get_by_role('button',name='Save template').click()
    expect(templates.locator('.svc-template-card').filter(has_text='outpost')).to_be_visible()
    assert any(call['action']=='configure' and call['spec']['version']==0x10003 for call in runtime_calls)
    section('Servers')
    template_filter=servers.get_by_role('combobox',name='Filter by template',exact=True)
    template_filter.click()
    p.get_by_role('listbox').get_by_role('option',name='outpost',exact=True).click()
    expect(servers).to_contain_text('No servers for this template.')
    servers.get_by_role('button',name='Start server',exact=True).click()
    start_template=servers.get_by_role('combobox',name='Template',exact=True)
    start_template.click()
    p.get_by_role('listbox').get_by_role('option',name='outpost',exact=True).click()
    mode['worker_ready']=False
    refresh.click()
    expect(start_template).to_be_disabled()
    mode['worker_ready']=True
    refresh.click()
    expect(start_template).to_be_enabled()
    expect(start_template).to_contain_text('outpost')
    servers.get_by_role('textbox',name='Instance key').fill('region-9')
    servers.get_by_role('button',name='Start server',exact=True).click()
    expect(servers.locator('.svc-instance-row')).to_contain_text('region-9')
    assert dict(action='start',template='outpost',key='region-9') in runtime_calls
    # The catalog has live Store inventory without a developer-release write
    # proof. It stays visible with events, but cannot be changed here.
    runtime_templates.append(dict(template='catalog-only',version=0x10000,seats=6,limit=1))
    runtime_servers.append(dict(id=14,key='catalog-sector',template='catalog-only',version=0x10000,
                                    desired='running',state='ready',generation=1,players=1,seats=6,cpuMillis=2))
    refresh.click()
    servers.get_by_role('combobox',name='Filter by template',exact=True).click()
    p.get_by_role('listbox').get_by_role('option',name='All templates').click()
    catalog_row=servers.locator('.svc-instance-row').filter(has_text='catalog-sector')
    catalog_row.click()
    detail=servers.get_by_role('region',name='Selected server')
    expect(detail).to_contain_text('Read-only')
    expect(detail.get_by_role('button',name=re.compile(r'^(Stop|Restart)$'))).to_have_count(0)
    expect(detail.get_by_role('button',name='Events',exact=True)).to_be_visible()
    section('Templates')
    expect(templates.locator('.svc-template-card').filter(has_text='catalog-only')).to_contain_text('Read-only')
    expect(templates.locator('.svc-template-card').filter(has_text='catalog-only').get_by_role('button',name='Settings')).to_have_count(0)
    section('Servers')
    # Inventory and diagnostics no longer share a gate. A scoped usage
    # failure does not hide independently returned production inventory.
    mode['usage']='fail'
    refresh.click()
    expect(servers.locator('.svc-instance-row').filter(has_text='region-9')).to_be_visible()
    section('Diagnostics')
    expect(svc.get_by_role('alert')).to_contain_text('Could not update live data')
    section('Servers')
    expect(servers.locator('.svc-instance-row').filter(has_text='region-9')).to_be_visible()
    mode['usage']='ok'

    # Switching realms must abort an old Inventory read, not leave production
    # rows visible after Testers' independent notice arrives.
    mode['hold_runtime']=True
    with p.expect_request('**/api/v1/developer/runtime/'+game):
        refresh.click()
    choose_env('Testers')
    expect(svc.get_by_role('link',name='Open Runtime on the other deployment')).to_be_visible()
    assert runtime_held
    earlier,old_runtime=runtime_held.pop()
    try: earlier.fulfill(json=old_runtime)
    except BrowserError: pass
    mode['hold_runtime']=False
    expect(svc.locator('.svc-instance-row')).to_have_count(0)
    mode['runtime_url']='javascript:alert(1)'
    choose_env('Development')
    expect(svc.get_by_text('Development and Testers share a separate Runtime worker.',exact=False)).to_be_visible()
    expect(svc.get_by_role('link',name='Open Runtime on the other deployment')).to_have_count(0)
    mode.pop('runtime_url')

    # On the isolated deployment, the shared live inventory is usable even
    # though metrics cannot be separated. No lifecycle write is exposed.
    mode['environment']='Development'
    p.reload()
    expect(global_env).to_contain_text('Development')
    expect(servers.locator('.svc-instance-row')).to_contain_text('test-sector')
    expect(servers.get_by_role('note')).to_contain_text('Shared Development and Testers worker · Read-only')
    expect(servers.get_by_role('button',name=re.compile(r'^(Stop|Restart|Start server)$'))).to_have_count(0)
    expect(servers.get_by_text('region-9')).to_have_count(0)
    servers.get_by_role('button',name='Events',exact=True).click()
    expect(servers.locator('.svc-server-events')).to_contain_text('Started')
    for width in (320,390,1280):
        p.set_viewport_size(dict(width=width,height=920))
        assert p.evaluate("document.documentElement.scrollWidth <= innerWidth"),width
        if width in (390,1280) and os.getenv('ARCLET_SCREENSHOTS'):
            svc.screenshot(path=Path(os.environ['ARCLET_SCREENSHOTS'])/f'runtime-shared-en-{width}.png')
    section('Templates')
    expect(templates.locator('.svc-template-card')).to_contain_text('shared-test')
    expect(templates.get_by_role('button',name=re.compile('^(Settings|New template)$'))).to_have_count(0)
    section('Diagnostics')
    expect(svc.get_by_role('heading',name='Unavailable in this environment')).to_be_visible()
    expect(svc.locator('.svc-usage,.svc-live-sessions')).to_have_count(0)
    section('Servers')
    expect(servers.locator('.svc-instance-row')).to_contain_text('test-sector')
    assert not errors,errors
    browser.close()
    print('ok  All five Services: shared navigation, localized docs, dropdown keyboard/focus, Runtime and cloud APIs, EN/UK mobile/desktop')
