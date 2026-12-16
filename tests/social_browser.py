"""One real browser and a second user on the console API, local Compose only."""
import os
import secrets
from playwright.sync_api import sync_playwright
from identity import PORT, send

name='Web'+secrets.token_hex(4)
peer='Pad'+secrets.token_hex(4)
password=secrets.token_hex(12)
device=dict(device=secrets.token_hex(32),slot=0)
device["token"]=send("register",device|dict(nick=name,password=password))["token"]
send("sync",device|dict(games={"snake":256},firmware="0.1.19"))
pad=dict(device=secrets.token_hex(32),slot=2)
pad['token']=send('register',pad|dict(nick=peer,password=password))['token']

def console(action,text=''):
    return send('social',pad|dict(nick=name,action=action,text=text))

with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'))
    p=browser.new_page(viewport=dict(width=360,height=740))
    p.set_default_timeout(20000)
    p.add_init_script("localStorage.setItem('arclet-language','uk')")
    p.goto(f'http://127.0.0.1:{PORT}/profile/')
    nav=p.get_by_role('navigation',name='Головна навігація')
    assert nav.get_by_role('link',name='Спільнота').get_attribute('href')=='/social/'
    def click(label):
        p.get_by_role('button',name=label,exact=True).click()
    p.locator('[name=nick]').fill(name)
    p.locator('[name=password]').fill(password)
    click('Увійти')
    p.get_by_role('heading',name='Мій профіль',exact=True).wait_for()
    p.get_by_role('heading',name='@'+name,exact=True).wait_for()
    user = dict(device=secrets.token_hex(32), slot=0)
    user['token'] = send('login', user | dict(nick=name, password=password))['token']
    award = dict(game='snake', code='fruit', title='Яблука', progress=2, goal=3)
    send('sync', user | dict(pull=True, award=award, games={}, firmware='0.1.12'))
    p.reload()
    p.get_by_text('Яблука · 2/3').wait_for()
    assert not p.locator('.id-contacts').count()
    click('Редагувати профіль')
    click('Аватар 4')
    p.locator('[aria-label="Аватар 4"][aria-pressed=true]').wait_for()
    assert console('profile')['items'][0]['avatar']=='3'
    png=p.locator('.id-hero>.id-row canvas').screenshot()
    with p.expect_response(lambda r:r.request.method=='POST' and '"action":"avatar"' in (r.request.post_data or '')):
        p.locator('input[type=file]').set_input_files(dict(name='icon.png',mimeType='image/png',buffer=png))
    assert len(console('profile')['items'][0]['avatar'])==144
    nav.get_by_role('link',name='Спільнота').click()
    p.get_by_role('heading',name='Спільнота',exact=True).wait_for()
    assert not p.locator('.id-hero').count()
    click('＋ Знайти')
    p.get_by_label('Пошук за іменем').fill(peer)
    click('Знайти')
    click('Додати в друзі')
    p.get_by_role('button',name='Скасувати запит').wait_for()
    click('← Друзі')
    console('accept')
    console('send','Вітаю! 👋')
    p.reload()
    friend=p.locator('.id-contact').filter(has_text='@'+peer)
    friend.locator('.id-count').wait_for()
    assert not p.locator('.conversation').count()
    friend.click()
    p.get_by_text('Вітаю! 👋').wait_for()
    assert not p.locator('.id-contacts').is_visible()
    assert p.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
    p.get_by_label('Повідомлення').fill('Привіт')
    click('👍')
    click('Надіслати')
    p.get_by_text('Привіт👍').wait_for()
    assert console('history')['items'][0]['text']=='Привіт👍'
    p.set_viewport_size(dict(width=1200,height=800))
    assert not p.locator('.lobby').count()
    assert not p.get_by_text('Запросити до гри').count()
    room=send('lobby',pad|dict(action='create',game='snake',version=256))['lobby']
    send('social',pad|dict(nick=name,action='invite',text='snake',code=room['code']))
    p.locator('.conversation code').filter(has_text=room['code']).wait_for()
    assert len(send('lobby',pad|dict(action='current'))['items'])==1
    p.once('dialog',lambda dialog:dialog.accept())
    p.get_by_label('Дії з контактом').click()
    click('Заблокувати')
    p.get_by_role('button',name='Розблокувати').wait_for()
    assert not p.locator('.conversation').count()
    p.get_by_label('Меню акаунта').click()
    p.get_by_role('link',name='Мій профіль').click()
    p.get_by_role('heading',name='@'+name,exact=True).wait_for()
    p.get_by_label('Меню акаунта').click()
    click('Вийти')
    p.get_by_role('heading',name='Увійти в Arclet ID').wait_for()
    browser.close()
    print('ok   mobile and desktop social UI, custom avatar, console invite, mutual chat, block')
