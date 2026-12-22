"""After web/npm run build: offline Chromium test using the real /id/ SPA and fixture API."""
import base64
import os
from catalog_browser_fixture import proxy_path, fulfill_v1, v1_documents
from pathlib import Path
from urllib.parse import urlparse
from playwright.sync_api import sync_playwright, expect

web = Path(__file__).resolve().parents[1] / 'web'
origin = 'https://arclet.test'
owner = dict(number=12, name='Breadboard Mono', owner=True, developer='allowed', serial='ARC-7C4M-2F9A-32KV', online=True, firmware='0.1.34', free=872*1024,
             games=dict(microcity=65792, ardubreakout=257, arduventure=65538),
             titles=dict(microcity='MicroCity', ardubreakout='ArduBreakout', arduventure='Arduventure'),
             queue=[dict(id=4, operation='update', state='running', game='microcity', nick='ostap', detail='download'),
                    dict(id=5, operation='install', state='pending', game='tiny', title='Tiny Dungeon', nick='player', detail='')])
player = dict(number=27, name='Тестова консоль', owner=False, serial='ARC-ABCD-EFGH-JKLM', online=False, firmware='0.1.30',
              free=0, games={'tetris':256}, queue=[dict(id=8, operation='remove', state='pending',
              game='other', nick='ostap', detail='')])
owner.update(storage=dict(internal=dict(state='mounted', free=400*1024, total=1024**2), sd=dict(state='mounted', free=6*1024**3, total=8*1024**3)), storageSeen='2026-01-02T03:04:05Z')
devices = [owner, player]
writes = []
failed = False
signed_in = True
catalog_status = 200
catalog_reads = []
icon = base64.b64encode(bytes([3])*256).decode()
catalog = v1_documents(dict(games=[dict(id='microcity', version='1.1.0', icon_base64=icon),
                                   dict(id='arduventure', version='1.0.2', icon_base64=icon)]))


def handle(route):
    req = route.request
    url = urlparse(req.url)
    path = url.path
    if proxy_path(req.url):
        catalog_reads.append(path)
        return fulfill_v1(route, catalog, catalog_status)
    if url.hostname != 'arclet.test':
        return route.abort()
    if path in ('/id/', '/', '/store/'):
        return route.fulfill(path=web/'index.html')
    if path in ('/id/app.css', '/id/app.js'):
        return route.fulfill(path=web/'dist'/path.split('/')[-1])
    if not path.startswith('/api/v1/id/'):
        return route.abort()
    assert req.method == 'POST'
    op = path.split('/')[-1]
    if op == 'me':
        return route.fulfill(json={'nick':'ostap'}, status=200 if signed_in else 401)
    if op == 'console-unlink':
        data = req.post_data_json
        assert data['console'] == owner['number']
        if data['action']=='inspect':
            return route.fulfill(json={'items':[{'nick':'Player2'}]})
        assert data==dict(console=12,action='confirm',nick='Player2')
        writes.append((op,data))
        devices.remove(owner)
        return route.fulfill(json={})
    if op == 'devices':
        return route.fulfill(json={'devices':devices}, status=503 if failed else 200)
    writes.append((op, url.query if op == 'import' else req.post_data_json))
    return route.fulfill(json={})


with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    p = browser.new_page(viewport=dict(width=1240, height=920))
    p.set_default_timeout(3000)
    errors = []
    p.on('pageerror', lambda e: errors.append(str(e)))
    p.route('**/*', handle)
    p.add_init_script("if (!localStorage.getItem('arclet-language')) localStorage.setItem('arclet-language','uk')")
    p.add_init_script("""Object.defineProperty(navigator,'clipboard',{value:{
        async writeText(value){if(window.denyCopy)throw Error('denied'); window.copiedSerial=value}
      }});""")
    p.goto(origin+'/id/')
    def button(name):
        return p.get_by_role('button', name=name, exact=True)

    def fit(width):
        p.set_viewport_size(dict(width=width, height=915))
        assert p.evaluate('document.documentElement.scrollWidth <= window.innerWidth'), width

    def snapshot(label):
        if os.getenv('SNAPSHOTS'):
            p.screenshot(path=os.environ['SNAPSHOTS']+'/arclet-consoles-built-'+label+'.png', full_page=True)

    expect(p.locator('.hero h2')).to_have_text(owner['name'])
    expect(p.locator('.hero .stats small')).to_have_text(['Прошивка','Вільне місце','Встановлено ігор','SD-карта'])
    expect(p.locator('.hero .stats strong')).to_have_text(['0.1.34','400 КіБ','3','6 / 8 ГіБ вільно'])
    expect(p.locator('.hero time')).to_have_count(0)
    expect(p.locator('.queueRow').first).to_contain_text('Tiny Dungeon')
    expect(p.locator('.game .gdesc')).to_have_text(['Версія 1.1.0','Версія 0.1.1','Версія 1.0.2'])
    expect(p.locator('.library .gameIcon svg.game-icon')).to_have_count(2)
    expect(p.locator('.library .game').filter(has_text='ArduBreakout').locator('.gameIcon')).to_have_text('AB')
    assert len(catalog_reads)==2 and not any('/games/' in path for path in catalog_reads), catalog_reads
    for glyph in p.locator('.library .game-icon').all():
        assert glyph.evaluate("svg=>svg.clientWidth===30 && svg.clientHeight===30 && getComputedStyle(svg.parentElement).overflow==='hidden'")
    expect(p.locator('.game-upload')).not_to_be_visible()
    fit(1240)
    snapshot('desktop')
    fit(390)
    snapshot('mobile')
    for w in [320,360,375,390,730,731,1240]:
        fit(w)
    for lang,label,copied,copy_error in [
        ('en','Copy serial number','Copied','Could not copy'),
        ('uk','Скопіювати серійний номер','Скопійовано','Не вдалося скопіювати'),
    ]:
        p.evaluate("lang=>localStorage.setItem('arclet-language',lang)",lang)
        p.reload()
        serial_copy=button(label)
        expect(serial_copy).to_have_attribute('title',label)
        expect(serial_copy).to_have_text(owner['serial'])
        expect(p.locator('.console-serial button')).to_have_count(1)
        for w in [320,390,1240]:
            fit(w)
            assert p.locator('.heroMain').evaluate("(row)=> Math.abs(row.firstElementChild.getBoundingClientRect().top-row.lastElementChild.getBoundingClientRect().top)<1"), w
            assert serial_copy.bounding_box()['height'] >= 44
            assert serial_copy.locator('.serial-pill').bounding_box()['height'] <= 32
            assert serial_copy.locator('.serial-pill').evaluate(
                "(pill)=>{const a=pill.getBoundingClientRect(),b=pill.closest('.hero').getBoundingClientRect();return a.left>=b.left && a.right<=b.right}"
            ), w
            p.evaluate('window.denyCopy=false; window.copiedSerial=null')
            serial_copy.locator('code').click()
            assert p.evaluate('window.copiedSerial') == owner['serial']
            expect(serial_copy.locator('.serial-check')).to_be_visible()
            expect(p.locator('.serial-status[role=status]')).to_have_text(copied)
            p.evaluate('window.copiedSerial=null')
            serial_copy.press('Enter')
            expect(serial_copy).to_be_focused()
            assert p.evaluate('window.copiedSerial') == owner['serial']
            p.evaluate('window.denyCopy=true')
            serial_copy.press('Space')
            expect(p.locator('.serial-status')).to_contain_text(copy_error)
            expect(serial_copy.locator('.serial-check')).to_have_count(0)
            expect(serial_copy.locator('code')).to_be_visible()
    p.get_by_label('Меню акаунта').click()
    expect(p.locator('.arc-header .arc-actions a[href="/profile/"]')).to_be_visible()
    expect(p.locator('.arc-header a[href="/developer/"]')).to_be_visible()
    p.keyboard.press('Escape')
    expect(p.locator('.arc-header .arc-actions-popup')).not_to_be_visible()
    button('Прив’язати консоль').click()
    p.locator('[name=code]').fill('8abc0012')
    button('Підтвердити код').click()
    expect(p.get_by_role('dialog')).to_contain_text('Код підтверджено')
    assert writes.pop() == ('approve',dict(code='8abc0012'))
    button('Закрити').click()
    for label,op in [('Підтвердити','accept'),('Відхилити','reject')]:
        button(label).click()
        expect(button(label)).to_be_enabled()
        assert writes.pop() == (op,dict(console=12,job=5))
    p.get_by_label('Дії консолі').click()
    button('Перейменувати').click()
    p.locator('.rename input').fill('Mono')
    button('Зберегти назву').click()
    expect(p.locator('.rename')).not_to_be_visible()
    assert writes.pop() == ('console-name',dict(console=12,action='rename',text='Mono'))
    button('Відкликати доступ').click()
    expect(button('Відкликати доступ')).to_be_enabled()
    assert writes.pop() == ('console-developer',dict(console=12,action='revoke'))
    p.get_by_role('searchbox').fill('break')
    expect(p.locator('.game')).to_have_count(1)
    p.get_by_label('Дії ArduBreakout').click()
    p.once('dialog',lambda dialog:dialog.dismiss())
    button('Видалити').click()
    assert not writes
    p.locator('.device').last.click()
    expect(p.locator('.hero h2')).to_have_text(player['name'])
    expect(p.locator('.hero')).to_contain_text('Офлайн')
    expect(p.get_by_text(player['serial'],exact=True)).to_have_count(0)
    expect(serial_copy).to_have_count(0)
    expect(p.locator('.hero .arc-actions')).to_have_count(0)
    expect(button('Підтвердити')).to_have_count(0)
    expect(p.get_by_role('searchbox')).to_have_value('')
    button('Скасувати').click()
    expect(button('Скасувати')).to_be_enabled()
    assert writes.pop() == ('cancel',dict(console=27,job=8))
    fit(390)
    p.get_by_label('Дії tetris').click()
    messages = []
    p.once('dialog',lambda dialog:(messages.append(dialog.message),dialog.accept()))
    button('Запит на видалення').click()
    expect(button('Скасувати')).to_be_enabled()
    assert 'Збереження залишаться' in messages[0] and player['name'] in messages[0]
    assert writes.pop() == ('enqueue',dict(console=27,game='tetris',operation='remove'))
    p.locator('.tools').click()
    p.locator('.game-upload input[type=file]').set_input_files(dict(name='game.j2p',mimeType='application/octet-stream',buffer=b'fixture'))
    button('Запит на встановлення').click()
    expect(p.locator('.game-upload [role=status]')).to_contain_text('Запит надіслано')
    assert writes.pop() == ('import','console=27')
    p.locator('.mobilePicker').click()
    p.get_by_role('option').first.click()
    expect(p.locator('.hero h2')).to_have_text(owner['name'])
    expect(p.locator('.game-upload')).not_to_be_visible()
    p.reload()
    expect(p.locator('.hero h2')).to_have_text(owner['name'])
    real_serial=owner.pop('serial')
    p.reload()
    expect(p.locator('.hero h2')).to_have_text(owner['name'])
    expect(serial_copy).to_have_count(0)
    owner['serial']='00:11:22:33:44:55'
    p.reload()
    expect(p.locator('.hero h2')).to_have_text(owner['name'])
    expect(serial_copy).to_have_count(0)
    owner['serial']=real_serial
    catalog_status = 503
    catalog_reads.clear()
    p.reload()
    expect(p.locator('.library .game')).to_have_count(3)
    expect(p.locator('.library .game').filter(has_text='MicroCity').locator('.gameIcon')).to_have_text('MC')
    expect(p.locator('.library .game-icon')).to_have_count(0)
    for w in [390,1240]:
        fit(w)
        summary=p.get_by_label('Дії консолі')
        summary.focus()
        summary.press('Enter')
        remove=button('Відв’язати консоль')
        rename=button('Перейменувати')
        expect(remove).to_have_css('color','rgb(255, 181, 167)')
        expect(rename).to_have_css('color','rgb(242, 245, 248)')
        for action in (rename,remove):
            glyph=action.locator('.arc-action-icon svg')
            expect(glyph).to_be_visible()
            expect(glyph).to_have_attribute('aria-hidden','true')
            expect(glyph).to_have_css('width','16px')
            assert glyph.evaluate("svg=>svg.getBoundingClientRect().right<=svg.closest('button').lastElementChild.getBoundingClientRect().left")
        assert rename.locator('svg path').get_attribute('d') != remove.locator('svg path').get_attribute('d')
        remove.hover()
        expect(remove).to_have_css('background-color','rgb(56, 37, 43)')
        p.keyboard.press('Tab')
        p.keyboard.press('Tab')
        expect(remove).to_be_focused()
        expect(remove).to_have_css('outline-color','rgb(255, 181, 167)')
        remove.press('Enter')
        dialog=p.get_by_role('dialog')
        cancel=dialog.get_by_role('button',name='Скасувати')
        expect(cancel).to_be_focused()
        confirm=dialog.get_by_role('button',name='Відв’язати консоль')
        owner_picker=dialog.get_by_role('combobox',name='Новий власник')
        expect(owner_picker).to_be_visible()
        expect(confirm).to_be_disabled()
        expect(confirm).to_have_css('color','rgb(255, 181, 167)')
        cancel.press('Escape')
        expect(dialog).to_have_count(0)
        expect(summary).to_be_focused()
        assert not writes
    summary.press('Enter')
    button('Відв’язати консоль').press('Enter')
    dialog=p.get_by_role('dialog')
    owner_picker=dialog.get_by_role('combobox',name='Новий власник')
    owner_picker.press('End')
    owner_picker.press('Enter')
    confirm=dialog.get_by_role('button',name='Відв’язати консоль')
    expect(dialog).to_contain_text('Власником консолі стане @Player2.')
    expect(dialog).to_contain_text('@ostap')
    confirm.press('Enter')
    expect(dialog).to_have_count(0)
    expect(p.locator('.hero h2')).to_have_text(player['name'])
    expect(button('Прив’язати консоль')).to_be_focused()
    assert writes.pop()==('console-unlink',dict(console=12,action='confirm',nick='Player2'))
    failed = True
    p.reload()
    expect(button('Спробувати знову')).to_be_visible()
    devices = []
    failed = False
    button('Спробувати знову').click()
    expect(p.locator('.card')).to_contain_text('Прив’яжіть консоль')
    p.get_by_label('Меню акаунта').click()
    button('Вийти').click()
    expect(p.locator('[name=nick]')).to_be_visible()
    assert writes.pop() == ('logout',{})
    p.goto(origin+'/id/?game=blocks')
    p.wait_for_url(origin+'/store/#blocks')
    assert not errors, errors
    assert not writes, writes
    browser.close()
    print('ok  consoles: responsive layout, code, queue, roles, rename, search, remove, import, retry, logout, redirect')
