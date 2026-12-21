"""Profile activity in the built Arclet website against an authenticated API fixture."""
import os
from datetime import datetime, timedelta, timezone
from pathlib import Path
from urllib.parse import urlparse

from catalog_browser_fixture import proxy_path, proxy_headers, v1_documents
from playwright.sync_api import expect, sync_playwright

root = Path(__file__).resolve().parents[1]
base = 'http://127.0.0.1:8787'
catalog = 'https://ostapyrih.github.io/Arclet-Store/'
today = datetime(2026, 12, 16, 16, tzinfo=timezone.utc)
mode = {'nick':'LongArcletUsername123456789','signed_in': True,'status': 200,'empty': False,'covers':True}
activity_reads, award_reads = [], []


def row(game, title, days=None, minutes=None, **extra):
    return dict(game=game, title=title, last_played=(today-timedelta(days=days)).isoformat() if days is not None else None,
                play_minutes=minutes, achievements=[], **extra)


recent = [row('microcity','MicroCity',0,522,unlocked_count=1),
          row('tinydungeon','Tiny Dungeon',1,205,declared_count=2,declared_earned=1), row('ardubreakout','ArduBreakout',6,0),
          row('arduventure','Arduventure',8),row('older','Legacy Game')]
recent[0]['achievements']=[dict(code='town',title='Found a town',goal=1,progress=1)]
recent[-1]['achievements']=[dict(code='gold',title='Golden key',goal=2,progress=2)]


files = v1_documents(dict(games=[dict(id=g['game'], name={'en':g['title']},
               version='1.0.0', cover=f"media/{g['game']}.svg") for g in recent[:-1]]))


def route(r):
    url=r.request.url
    path=urlparse(url).path
    if proxy_path(url) or url.startswith(catalog):
        key=proxy_path(url) or url.removeprefix(catalog)
        if key in files:
            assert '/games/' not in key, key
            return r.fulfill(json=files[key],headers=proxy_headers)
        return r.fulfill(status=200 if mode['covers'] else 404,content_type='image/svg+xml',
             body='<svg xmlns="http://www.w3.org/2000/svg" width="130" height="65"><rect width="130" height="65" fill="#446588"/></svg>')
    if path in ('/profile/','/social/','/id/'):
        return r.fulfill(path=root/'web/index.html')
    if path in ('/id/app.js','/id/app.css'):
        return r.fulfill(path=root/'web/dist'/path.rsplit('/',1)[1])
    if path=='/api/v1/id/me':
        return r.fulfill(status=200 if mode['signed_in'] else 401,json={'nick':mode['nick'],'avatar':'1'})
    if path=='/api/v1/id/game-achievements/tinydungeon':
        if mode.get('award_error'):
            return r.fulfill(status=503)
        return r.fulfill(json=dict(earned=1,total=2,achievements=[
            dict(state='earned',code='first',goal=1,progress=1,name={'en':'First steps','uk':'Перші кроки'},description={},has_icon=False),
            dict(state='secret')], previously_earned=[dict(code='old',title='Old badge',goal=1)]))
    if path=='/api/v1/id/profile-activity':
        activity_reads.append(r.request.post_data_json)
        return r.fulfill(status=mode['status'],json=dict(recent=[] if mode['empty'] else recent,
                         has_older_achievements=not mode['empty']))
    if path=='/api/v1/id/social':
        payload=r.request.post_data_json
        if payload['action']=='profile':
            return r.fulfill(json=dict(items=[dict(nick=mode['nick'],avatar='1',status='online',state='self')]))
        if payload['action']=='awards':
            cursor=payload['cursor']
            award_reads.append(cursor)
            return r.fulfill(json=dict(items=[dict(id=1,game='old-game',text='True old achievement · 3/3')]
                                  if cursor==0 else [dict(id=2,game='second',text='Older achievement · 1/5')], next=42 if cursor==0 else 0))
        return r.fulfill(json=dict(items=[]))
    return r.fulfill(status=404,body='')


with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page=browser.new_page(viewport=dict(width=1280,height=900),timezone_id='UTC')
    page.clock.set_fixed_time(today)
    page.set_default_timeout(5000)
    errors=[]
    page.on('pageerror',lambda error:errors.append(str(error)))
    page.route('**/*',route)
    page.goto(base+'/profile/')
    expect(page.get_by_role('heading',name='My profile')).to_be_visible()
    expect(page.get_by_role('heading',name='Recent activity')).to_be_visible()
    expect(page.get_by_role('button',name='Edit profile')).to_be_visible()
    rows=page.locator('.activity-game')
    expect(rows.locator('h3')).to_have_text([g['title'] for g in recent])
    expect(rows.locator('.activity-game-total strong')).to_have_text(['8h 42m','3h 25m','0m','—','—'])
    expect(rows.nth(0).locator('time')).to_have_text('Played today')
    expect(rows.nth(1).locator('time')).to_have_text('Played yesterday')
    expect(rows.nth(4)).to_contain_text('Last played date unavailable')
    expect(rows.nth(0).get_by_role('link',name='MicroCity')).to_have_attribute('href','/store/#microcity')
    expect(rows.nth(0).locator('img')).to_have_attribute('src',catalog+'media/microcity.svg')
    assert not award_reads and activity_reads==[{}]
    expect(rows.nth(2).locator('.activity-awards')).to_have_count(0)
    expect(rows.nth(0).locator('summary')).to_contain_text('1 unlocked')
    rows.nth(0).locator('summary').press('Enter')
    expect(rows.nth(0).get_by_text('Found a town')).to_be_visible()
    expect(rows.nth(4).locator('.activity-badges span')).to_have_attribute('title','Golden key')
    page.locator('.activity-archive summary').click()
    expect(page.get_by_text('True old achievement',exact=False)).to_be_visible()
    page.get_by_role('button',name='Next').click()
    expect(page.get_by_text('Older achievement',exact=False)).to_be_visible()
    assert award_reads==[0,42]
    page.get_by_role('button',name='Edit profile').click()
    expect(page.get_by_role('button',name='Avatar 2')).to_be_visible()
    page.get_by_role('button',name='Done').click()
    for locale in ('en','uk'):
        page.evaluate("locale=>localStorage.setItem('arclet-language',locale)",locale)
        page.reload()
        expect(rows).to_have_count(5)
        detail=rows.nth(1)
        expect(detail.locator('summary')).to_contain_text('1 / 2')
        mode.update(award_error=True)
        detail.locator('summary').click()
        expect(detail.get_by_role('alert')).to_contain_text('Could not load achievements' if locale=='en' else 'Не вдалося завантажити досягнення')
        detail.locator('summary').click()
        mode.update(award_error=False)
        detail.locator('summary').click()
        expect(detail).to_contain_text('Secret achievement' if locale=='en' else 'Секретне досягнення')
        expect(detail).to_contain_text('First steps' if locale=='en' else 'Перші кроки')
        expect(detail).to_contain_text('Old badge')
        for width in (320,390,430,1280):
            page.set_viewport_size(dict(width=width,height=900))
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'),(locale,width)
            if locale=='uk' and width in (390,1280) and os.getenv('PROFILE_SCREENSHOTS'):
                page.screenshot(path=f'/tmp/arclet-profile-built-{width}.png',full_page=True)
    mode.update(status=503)
    page.reload()
    expect(page.get_by_role('alert')).to_contain_text('Не вдалося завантажити нещодавню активність')
    mode.update(status=200,empty=True)
    page.get_by_role('button',name='Спробувати ще раз').click()
    expect(page.get_by_text('Активності ще немає.')).to_be_visible()
    mode.update(empty=False,covers=False)
    page.reload()
    expect(rows.first.locator('img')).to_have_count(0)
    expect(rows.first.locator('.activity-art')).to_have_text('MI')
    mode.update(status=404)
    page.reload()
    expect(page.locator('.activity-archive summary')).to_be_visible()
    page.locator('.activity-archive summary').click()
    expect(page.get_by_text('True old achievement',exact=False)).to_be_visible()
    reads=len(activity_reads)
    page.goto(base+'/social/')
    expect(page.get_by_role('heading',name='Спільнота')).to_be_visible()
    assert len(activity_reads)==reads
    mode.update(signed_in=False)
    page.goto(base+'/profile/')
    expect(page.locator('[name=nick]')).to_be_visible()
    expect(rows).to_have_count(0)
    assert len(activity_reads)==reads
    assert not errors,errors
    browser.close()
    print('ok  profile activity, real dates, duration, badges, legacy access, editing, EN/UK mobile & desktop, signed-out')
