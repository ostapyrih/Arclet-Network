"""Aggregate developer analytics in the real bundle against local fixtures."""
import base64
import os
from datetime import date, timedelta
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

web = Path(__file__).resolve().parents[1] / 'web'
base = 'http://127.0.0.1:8787'
icon = base64.b64encode(bytes([104, 190, 245, 255] * 64)).decode()
games = [
    dict(game='ardubreakout', title='ArduBreakout', installs=129, updates=32, active_players=74),
    dict(game='tinydungeon', title='Tiny Dungeon', installs=174, updates=83, active_players=103),
    dict(game='microcity', title='microcity', installs=241, updates=28, active_players=132),
    dict(game='arduventure', title='Arduventure', installs=89, updates=18, active_players=42),
]
mode = dict(status=200, empty=False, zero=False, catalog=True, user=True)
pending, reads, errors = [], [], []


def overview(period):
    days = [dict(date=str(date(2026, 12, 16)-timedelta(days=period-1-i)),
                 web_installs=0 if mode['zero'] else i//2+5, console_installs=0 if mode['zero'] else 5+i%8,
                 active_players_7d=0 if mode['zero'] else 30+4*i+i%7) for i in range(period)]
    rows = [] if mode['empty'] else games
    if mode['zero']:
        rows = [dict(game='grant', title='grant', installs=0, updates=0, active_players=0)]
    return dict(days=days, games=rows, installs=sum(g['installs'] for g in rows),
                updates=sum(g['updates'] for g in rows),
                active_players=(248 if period == 30 else 91) if rows and not mode['zero'] else 0)


def route(r):
    url = r.request.url
    if url.startswith(base+'/developer/'):
        r.fulfill(path=web/'index.html')
    elif url in (base+'/id/app.js', base+'/id/app.css'):
        r.fulfill(path=web/'dist'/url.split('/')[-1])
    elif url == base+'/api/v1/id/me':
        r.fulfill(status=200 if mode['user'] else 401, json=dict(nick='Dev') if mode['user'] else {})
    elif url == base+'/api/v1/id/developer':
        r.fulfill(json=dict(developer=[], reviewer=True))
    elif url == base+'/api/v1/id/store-analytics-overview':
        body = r.request.post_data_json
        assert r.request.method == 'POST' and body in ({'period': 7}, {'period': 30})
        reads.append(body['period'])
        if mode['status'] == 0:
            pending.append(r)
        else:
            r.fulfill(status=mode['status'], json=dict(overview=overview(reads[-1])))
    elif url == base+'/api/v1/id/store-analytics':
        assert r.request.post_data_json == dict(game='microcity')
        r.fulfill(json={'storeAnalytics': [dict(game='microcity', installs=5, updates=2, active7=3, active30=4)]})
    elif url == 'https://ostapyrih.github.io/Arclet-Store/catalog.json':
        r.fulfill(status=200 if mode['catalog'] else 503, headers={'access-control-allow-origin': '*'},
                  json=dict(games=[dict(id='microcity', name={'en': 'MicroCity'}, icon_base64=icon)]))
    else:
        r.fulfill(status=404, body='')


with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM', '/usr/bin/chromium'),
        args=['--no-sandbox', '--disable-gpu', '--no-zygote', '--single-process'])
    page = browser.new_page(viewport=dict(width=1280, height=920), is_mobile=True, has_touch=True)
    page.set_default_timeout(5000)
    page.on('pageerror', lambda error: errors.append(str(error)))
    page.route('**/*', route)
    page.goto(base+'/developer/analytics/')
    nav = page.get_by_role('navigation', name='Developer Console')
    expect(nav.get_by_role('link', name='Analytics')).to_have_attribute('aria-current', 'page')
    expect(nav.get_by_role('link')).to_have_count(4)
    expect(page.locator('.overall-icon svg')).to_have_count(1)
    expect(page.locator('.overall-totals dd:first-of-type')).to_have_text(['633', '161', '248'])
    expect(page.locator('.overall-controls>span')).to_contain_text('Nov 17 – Dec 16 · UTC')
    rows = page.locator('.overall-row')
    expect(rows.first).to_contain_text('MicroCity')
    expect(rows.first).to_have_attribute('href', '/developer/games/microcity/?view=analytics')
    assert reads == [30]
    for width in (1280, 730, 390, 360, 320):
        page.set_viewport_size(dict(width=width, height=900))
        assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'), width
        if width in (1280, 390) and os.getenv('ARCLET_ANALYTICS_SCREENSHOTS'):
            page.screenshot(path=f'/tmp/arclet-analytics-{width}.png', full_page=True)
    first, second = page.get_by_role('slider').all()
    first.press('Home')
    expect(first).to_have_attribute('aria-valuenow', '1')
    expect(page.locator('.analytics-readout').first).to_contain_text('Web Store5')
    first.press('ArrowRight')
    expect(first).to_have_attribute('aria-valuenow', '2')
    second.tap(position=dict(x=1, y=12))
    expect(second).to_have_attribute('aria-valuenow', '1')
    expect(page.locator('.analytics-readout').last).to_be_visible()
    page.get_by_role('combobox').click()
    page.get_by_role('option', name='Sort: Updates ↓').click()
    expect(rows.first).to_contain_text('Tiny Dungeon')
    page.locator('.overall-help summary').click()
    expect(page.locator('.overall-help p').last).to_be_visible()
    mode['status'] = 0
    page.get_by_role('button', name='7 days').click()
    expect(page.get_by_text('Loading analytics…')).to_be_visible()
    expect(rows).to_have_count(0)
    mode['status'] = 200
    page.get_by_role('button', name='30 days').click()
    expect(rows).to_have_count(4)
    pending.pop().fulfill(json=dict(overview=overview(7)))
    expect(first).to_have_attribute('aria-valuemax', '30')
    page.get_by_role('button', name='7 days').click()
    expect(first).to_have_attribute('aria-valuemax', '7')
    expect(page.locator('.overall-totals dd:first-of-type').last).to_have_text('91')
    expect(page.locator('.overall-controls>span')).to_contain_text('Dec 10 – Dec 16')
    assert reads == [30, 7, 30, 7]
    expect(rows.first).to_contain_text('Tiny Dungeon')
    rows.filter(has_text='MicroCity').click()
    expect(page).to_have_url(base+'/developer/games/microcity/?view=analytics')
    expect(page.locator('.usage-grid')).to_be_visible()
    mode.update(status=503, catalog=False)
    page.goto(base+'/developer/usage/')
    expect(page.get_by_role('alert')).to_contain_text('Could not load analytics')
    mode.update(status=200, empty=True)
    page.get_by_role('button', name='Retry').click()
    expect(page.get_by_text('No games are linked', exact=False)).to_be_visible()
    mode.update(empty=False, zero=True)
    page.reload()
    expect(page.locator('.analytics-no-data')).to_have_count(2)
    expect(rows.first).to_contain_text('grant')
    mode.update(zero=False)
    page.evaluate("localStorage.setItem('arclet-language','uk')")
    page.reload()
    expect(page.get_by_role('heading', name='Аналітика')).to_be_visible()
    expect(rows.first).to_contain_text('microcity')
    for width in (320, 360, 390, 430, 768, 1280):
        page.set_viewport_size(dict(width=width, height=900))
        assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'), width
        assert page.locator('.overall-totals dd:first-of-type').evaluate_all(
            'items=>new Set(items.map(item=>item.getBoundingClientRect().top)).size === 1'), width
        if width == 320 and os.getenv('ARCLET_ANALYTICS_SCREENSHOTS'):
            page.screenshot(path='/tmp/arclet-analytics-uk.png', full_page=True)
    mode.update(user=False)
    page.reload()
    expect(page.locator('input[name=nick]')).to_be_visible()
    expect(rows).to_have_count(0)
    assert not errors, errors
    browser.close()

print('ok   aggregate analytics, UTC periods, stale requests, sorted games, chart keyboard/touch, mobile, session and empty states')
