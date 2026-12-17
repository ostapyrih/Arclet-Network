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
    dict(version=0x10001, kind='sessions', stage='development', registered=True, published=False,
         wasm=True, wasm_registered=True, rpc=None, capacity=4, player_create=True, relay=True, can_save=False),
    dict(version=0x10000, kind='world', stage='production', registered=True, published=True,
         wasm=True, wasm_registered=True, rpc=True, capacity=8, player_create=True, relay=False, can_save=True),
    dict(version=0x10002, kind='sessions', stage='unregistered', registered=False, published=False,
         wasm=True, wasm_registered=False, rpc=None, capacity=4, player_create=False, relay=True, can_save=False),
]
mode = dict(usage='fail', write=200, reads=0, nick='Sample', environment='Production')
held, writes, errors = [], [], []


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
        assert body['action'] in ('list', 'get'), body
        data = [project] if body['action']=='list' else dict(project, assets={}, builds=[], submissions=[], testers=[])
        return r.fulfill(json=dict(developer=data))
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
                        legacyPublicLobbyCount=3, queue=3, joinablePublicSessionCount=7, achievements=10,
                        maxRecords=5, usageMonth=period, snapshotAt='2026-12-16T19:11:10Z', releases=samples)
        data = dict(Game=game, Environment=mode['environment'], Minutes=23 if period=='2023-02' else 12, AvgCCU=1,
                    Peak=3, Ingress=12000, Egress=21000, Calls=12, ComputeSeconds=0.1,
                    Stored=169, Reads=8, Writes=17, StorageBudget=500, Rooms=[], Errors=[], Services=services)
        if mode['usage']=='hold':
            held.append((r, data))
            return
        return r.fulfill(json=dict(usage=[data]))
    r.fulfill(status=404, body='')


with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'), args=['--no-sandbox'])
    p = browser.new_page(viewport=dict(width=390, height=900))
    p.set_default_timeout(5000)
    p.route('**/*', route)
    use_v1_catalog(p)
    p.on('pageerror', lambda e: errors.append(str(e)))
    p.goto(url)
    svc = p.locator('.services')
    settings = svc.locator('.match-options')
    limit = settings.locator('[name=max_players]')
    switch = settings.get_by_role('switch')
    submit = settings.locator('button[type=submit]')
    refresh = svc.locator('.svc-heading button')
    def tab(key):
        svc.locator(f'a[href="#{key}"]').click()
    expect(svc.get_by_role('alert')).to_contain_text('Could not update usage')
    expect(limit).to_have_value('4')
    limit.fill('12')
    expect(switch).not_to_be_checked()
    tab('runtime')
    switch.click()
    assert not writes
    tab('matches')
    expect(limit).to_have_value('12')
    mode['usage'] = 'hold'
    refresh.click()
    expect(svc).to_contain_text('Updating usage')
    expect(limit).to_have_value('12')
    assert held
    req, data = held.pop()
    req.fulfill(json=dict(usage=[data]))
    expect(svc.locator('.svc-time')).to_contain_text('19:11:10 UTC')
    mode['usage'] = 'ok'
    svc.locator('input[type=month]').fill('2023-02')
    expect(svc.locator('.svc-stats dd').first).to_have_text('23')
    expect(limit).to_have_value('12')
    p.reload()
    expect(limit).to_have_value('12')
    expect(switch).not_to_be_checked()
    submit.click()
    expect(settings.get_by_role('status')).to_contain_text('Saved')
    assert len(writes)==1 and writes[0]['services']==dict(matches=False, runtime=True)
    assert writes[0]['manifest']['sessions']['max_players']==12
    assert writes[0]['manifest']['version']=='1.0.1'
    assert 'listing' not in writes[0]
    switch.click()
    limit.fill('15')
    settings.get_by_role('button', name='Cancel').click()
    expect(switch).not_to_be_checked()
    expect(limit).to_have_value('12')
    assert len(writes)==1
    limit.fill('33')
    tab('runtime')
    expect(submit).to_be_disabled()
    tab('matches')
    limit.fill('13')
    mode['write'] = 503
    submit.click()
    expect(settings.get_by_role('alert')).to_contain_text('Change not saved')
    before = mode['reads']
    p.wait_for_timeout(4300)
    assert mode['reads']>before
    expect(settings.get_by_role('alert')).to_contain_text('Change not saved')
    mode['write'] = 409
    submit.click()
    config['revision'] += 1
    config['manifest']['sessions']['max_players'] = 8
    expect(settings.get_by_role('alert')).to_contain_text('changed elsewhere')
    before = mode['reads']
    p.wait_for_timeout(4300)
    assert mode['reads']>before
    expect(limit).to_have_value('13')
    expect(settings.get_by_role('alert')).to_contain_text('changed elsewhere')
    expect(submit).to_be_disabled()
    settings.get_by_role('button', name='Discard and reload').click()
    expect(limit).to_have_value('8')
    mode['write'] = 200
    limit.fill('16')
    mode['nick'] = 'AnotherOwner'
    p.reload()
    expect(limit).to_have_value('8')
    mode['nick'] = 'Sample'
    p.reload()
    expect(limit).to_have_value('16')
    settings.get_by_role('button', name='Cancel').click()
    tab('matches')
    expect(svc.locator('.svc-stats').nth(1).locator('dd')).to_have_text(['0','7','3'])
    expect(svc.locator('.svc-version').nth(1)).to_contain_text('Player hosting')
    expect(svc.locator('.svc-version').last).to_contain_text('WASM module missing')
    tab('runtime')
    expect(svc.locator('.svc-version').first).to_contain_text('RPC unknown')
    expect(svc.locator('.svc-version').nth(1)).to_contain_text('arc_rpc exported')
    expect(svc.locator('.svc-version').nth(1)).to_contain_text('RPC requires a Sessions policy')
    expect(svc).to_contain_text('25 B')
    for retired in ('48 B', '96 B', '169 B', 'Game records', 'backup'):
        expect(svc).not_to_contain_text(retired)
    expect(svc.get_by_role('progressbar')).to_have_count(0)
    expect(svc.locator('a[href="#storage"]')).to_have_count(0)
    # A mix of old and live draft fields keeps the latter, and never saves storage.
    p.evaluate("([key,rev])=>sessionStorage.setItem(key,JSON.stringify({revision:rev,flags:{storage:false,runtime:true}}))",
               ['arclet:services:v1:Sample:'+game,config['revision']])
    p.reload()
    expect(settings.locator('.svc-dirty')).to_have_text('Unsaved: Runtime')
    submit.click()
    expect(settings.get_by_role('status')).to_contain_text('Saved')
    assert writes[-1]['services']==dict(runtime=True)
    tab('cloud-data')
    expect(svc.locator('.cd-root')).to_contain_text('Cloud Data is not enabled for this project.')
    expect(svc.locator('.cd-root form')).to_have_count(0)
    tab('awards')
    expect(svc.locator('input[type=month]')).to_have_count(0)
    expect(svc).to_contain_text('Unlocks · all time')
    expect(svc.locator('.svc-test a').first).to_have_attribute('href','?view=builds#build-upload')
    expect(svc.locator('.svc-test a').last).to_have_attribute('href','?view=access')
    for locale in ('en','uk'):
        mode['environment'] = 'Development' if locale=='uk' else 'Production'
        p.evaluate("lang=>localStorage.setItem('arclet-language',lang)", locale)
        p.goto(url+'#matches')
        p.reload()
        expect(svc.locator('.env')).to_have_text(mode['environment'])
        limit.fill('14')
        for width in (320,390,1280):
            p.set_viewport_size(dict(width=width,height=920))
            for key in ('runtime','awards','matches'):
                tab(key)
                svc.locator('summary').click()
                assert p.evaluate("document.documentElement.scrollWidth <= innerWidth"), (locale,width,key)
                assert svc.locator('nav').evaluate("""nav=>{
                  const links=[...nav.children], pos=links.map(x=>x.getBoundingClientRect())
                  return links.every(a=>a.scrollWidth<=a.clientWidth+1) && (innerWidth>760 ||
                    pos[0].y===pos[1].y&&pos[2].y===pos[3].y&&pos[2].y>pos[0].y&&pos.every(b=>b.height>=44))
                }"""), (locale,width,key)
                svc.locator('summary').click()
                if os.getenv('ARCLET_SCREENSHOTS') and key in ('matches','runtime') and width in (320,1280):
                    p.screenshot(path=f'/tmp/services-ui-{key}-{locale}-{width}.png', full_page=True)
        expect(limit).to_have_value('14')
    # A new Sessions policy must not implicitly enable an absent SDK flag.
    config.update(revision=12, services={}, manifest={})
    p.evaluate("localStorage.setItem('arclet-language','en')")
    p.reload()
    settings.get_by_role('button', name='Discard and reload').click()
    settings.get_by_role('button', name='Use defaults').click()
    submit.click()
    expect(settings.get_by_role('status')).to_contain_text('Saved')
    assert writes[-1]['services']==dict(matches=False)
    assert writes[-1]['manifest']['sessions']['max_players']==4
    # Active user opted into matchmaking; no manifest should be sent for just a flag.
    switch.click()
    submit.click()
    expect(settings.get_by_role('status')).to_contain_text('Saved')
    assert writes[-1]==dict(revision=13, services=dict(matches=True))
    assert not errors, errors
    browser.close()
    print('ok  Services: draft/cancel/reload, 409 and 503 across polls, partial outage, scoped usage, readiness, en+uk 320/390/1280')
