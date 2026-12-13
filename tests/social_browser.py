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
    p.goto(f'http://127.0.0.1:{PORT}/social/')
    nav=p.get_by_role('navigation',name='Основна навігація')
    assert nav.get_by_role('link',name='Профіль').get_attribute('aria-current')=='page'
    def click(label):
        p.get_by_role('button',name=label,exact=True).click()
    p.locator('[name=nick]').fill(name)
    p.locator('[name=password]').fill(password)
    click('Увійти')
    p.get_by_role('heading',name='Профіль',exact=True).wait_for()
    p.get_by_role('heading',name='@'+name,exact=True).wait_for()
    user = dict(device=secrets.token_hex(32), slot=0)
    user['token'] = send('login', user | dict(nick=name, password=password))['token']
    award = dict(game='snake', code='fruit', title='Яблука', progress=2, goal=3)
    send('sync', user | dict(pull=True, award=award, games={}, firmware='0.1.12'))
    click('Досягнення')
    p.get_by_text('snake · Яблука · 2/3').wait_for()
    click('Аватар 4')
    p.wait_for_timeout(500)
    assert console('profile')['items'][0]['avatar']=='3'
    png=p.locator('.person canvas').screenshot()
    with p.expect_response(lambda r:r.request.method=='POST' and '"action":"avatar"' in (r.request.post_data or '')):
        p.locator('input[type=file]').set_input_files(dict(name='icon.png',mimeType='image/png',buffer=png))
    assert len(console('profile')['items'][0]['avatar'])==144
    p.get_by_label('Пошук за ніком').fill(peer)
    click('Знайти')
    click('Додати до друзів')
    p.get_by_role('button',name='Скасувати запит').wait_for()
    console('accept')
    console('send','Вітаю! 👋')
    p.get_by_text('Вітаю! 👋').wait_for()
    assert p.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
    p.get_by_label('Повідомлення').fill('Привіт')
    click('👍')
    click('Надіслати')
    p.get_by_text('Привіт👍').wait_for()
    assert console('history')['items'][0]['text']=='Привіт👍'
    p.set_viewport_size(dict(width=1200,height=800))
    click('Запросити до гри')
    click('Створити й запросити @'+peer)
    code=p.locator('.lobby code').inner_text()
    p.get_by_text('Запрошення надіслано @'+peer).wait_for()
    assert console('history')['items'][0]['text']==code
    args=pad|dict(code=code,game='snake',version=256)
    send('lobby',args|dict(action='join'))
    send('lobby',args|dict(action='ready'))
    click('Я готовий')
    click('Почати матч')
    p.get_by_text('Лобі закрито',exact=False).wait_for()
    click('Закрити кімнату')
    p.get_by_role('button',name='Створити приватну кімнату').wait_for()
    room=send('lobby',pad|dict(action='create',game='snake',version=256))['lobby']
    send('social',pad|dict(nick=name,action='invite',text='snake',code=room['code']))
    click('Лобі '+room['code'])
    click('Увійти за кодом')
    p.get_by_role('button',name='Вийти з кімнати').wait_for()
    assert len(send('lobby',pad|dict(action='current'))['items'])==2
    click('Вийти з кімнати')
    p.get_by_role('button',name='Створити приватну кімнату').wait_for()
    p.once('dialog',lambda dialog:dialog.accept())
    click('Заблокувати')
    p.get_by_role('button',name='Розблокувати').wait_for()
    assert not p.locator('.conversation').count()
    click('← До мого профілю')
    p.get_by_role('heading',name='@'+name,exact=True).wait_for()
    click('Вийти')
    p.get_by_role('heading',name='Вхід в Arclet ID').wait_for()
    browser.close()
    print('ok   mobile and desktop social UI, custom avatar, console invite, mutual chat, block')
