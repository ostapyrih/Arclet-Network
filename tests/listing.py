"""Run against disposable local Compose. Intercept GitHub-bound uploads."""
import os
import secrets
from identity import PORT, send
from services import sql
from playwright.sync_api import sync_playwright, expect

key = secrets.token_hex(5)
game = 'demo-' + key
cookie = send('register', dict(nick='D'+key, password=secrets.token_hex(12)))['cookie']
send('developer', dict(action='create', game=game, titleEN='Orbital Garden'), cookie=cookie)
a, b, cover, icon = ('a'*128+'.png', 'b'*128+'.png', 'd'*128+'.png', 'e'*128+'.png')
sql(f"""UPDATE developer_projects SET assets='{{"cover":"{cover}","icon":"{icon}","screen1":"{a}","screen3":"{b}"}}'
        WHERE game='{game}'""")
with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page = browser.new_page()
    page.set_default_timeout(6000)
    page.add_init_script("localStorage.setItem('arclet-language','uk')")
    name, value = cookie.split('=',1)
    page.context.add_cookies([dict(name=name,value=value,domain='127.0.0.1',path='/',secure=True)])
    uploads = []
    def fixture(route):
        if route.request.method == 'POST':
            uploads.append(route.request.url.split('/')[-1])
            route.fulfill(status=204)
        else:
            route.fulfill(content_type='image/svg+xml',body='<svg xmlns="http://www.w3.org/2000/svg" width="160" height="120"><rect width="160" height="120" fill="#334455"/></svg>')
    page.route('**/api/v1/developer/assets/**',fixture)
    page.route('**/api/v1/developer/releases/**',fixture)
    url = f'http://127.0.0.1:{PORT}/developer/games/{game}/'
    for view in ['builds','listing']:
        page.goto(url+'?view='+view)
        page.locator('.file-drop').first.wait_for()
        assert not page.locator('input[type=file]:visible, .dev-panel select').count()
        for width in [1280,360]:
            page.set_viewport_size(dict(width=width,height=920))
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
            icon_box = page.locator('.dev-project-heading .dev-game-icon').bounding_box()
            title_box = page.locator('.dev-project-heading :is(h1,h2)').bounding_box()
            assert icon_box['x'] + icon_box['width'] <= title_box['x']
            assert icon_box['y'] < title_box['y'] + title_box['height']
            if os.getenv('ARCLET_SCREENSHOTS'):
                page.screenshot(path=f'/tmp/editor-{view}{width}.png',full_page=True)
        if view=='builds':
            page.locator('input[accept=".arcb"] + button.file-drop').evaluate("""button=>{
              const dt=new DataTransfer()
              dt.items.add(new File(['build'],'demo.arcb'))
              button.dispatchEvent(new DragEvent('drop',{dataTransfer:dt,bubbles:true}))
            }""")
            page.locator('[role=status]').wait_for()
            assert uploads == [game]
    editor = page.locator('.listing-editor')
    english = editor.get_by_role('button',name='English')
    ukrainian = editor.get_by_role('button',name='Українська')
    expect(english).to_have_attribute('aria-pressed','true')
    expect(editor.get_by_role('textbox')).to_have_count(0)
    editor.get_by_role('button',name='Редагувати: Назва гри').click()
    expect(editor.get_by_role('textbox',name='Назва гри')).to_have_value('Orbital Garden')
    editor.get_by_role('button',name='Редагувати: Опис').click()
    body = editor.locator('textarea')
    body.fill('Unsaved text')
    ukrainian.click()
    editor.get_by_role('button',name='Редагувати: Опис').click()
    expect(body).to_have_value('')
    body.fill('Український опис')
    english.click()
    expect(body).to_have_value('Unsaved text')
    banner = page.locator('.media-cover img')
    expect(banner).to_have_attribute('src',f'/api/v1/developer/assets/{game}/{cover}')
    expect(page.locator('.dev-project-heading .dev-game-icon img')).to_have_attribute('src',f'/api/v1/developer/assets/{game}/{icon}')
    expect(page.locator('.media-manager .media-icon')).to_have_count(0)
    first = page.locator('.media-grid .media-preview').first
    assert banner.bounding_box()['y'] < first.bounding_box()['y']
    expect(page.locator('.media-grid .media-actions button')).to_have_count(2)
    expect(page.locator('.media-grid .media-grip')).to_have_count(2)
    first.press('Alt+ArrowRight')
    expect(page.locator('.media-grid img').first).to_have_attribute('src',f'/api/v1/developer/assets/{game}/{b}')
    page.locator('input[multiple]').set_input_files([
        dict(name=x+'.png',mimeType='image/png',buffer=b'fixture') for x in 'xy'])
    expect(page.locator(".file-drop").first).to_be_enabled()
    assert uploads == [game,'screen2','screen4']
    expect(body).to_have_value('Unsaved text')
    ukrainian.click()
    expect(body).to_have_value('Український опис')
    save=editor.get_by_role('button',name='Зберегти лістинг')
    expect(save).to_be_disabled()
    editor.get_by_role('combobox',name='Категорія в магазині').click()
    page.get_by_role('option',name='Симулятор').click()
    expect(save).to_be_enabled()
    save.click()
    expect(page.locator('.dev-notice[role=status]')).to_be_visible()
    expect(ukrainian).to_have_attribute('aria-pressed','true')
    page.reload()
    expect(editor.get_by_text('Unsaved text',exact=True)).to_be_visible()
    ukrainian.click()
    expect(editor.get_by_text('Український опис',exact=True)).to_be_visible()
    expect(page.locator('.media-grid img').first).to_have_attribute('src',f'/api/v1/developer/assets/{game}/{b}')
    c = 'c'*128+'.png'
    sql(f"""UPDATE developer_projects SET assets=assets||'{{"screen5":"{c}"}}' WHERE game='{game}'""")
    page.reload()
    cards = page.locator('.media-grid .media-preview')
    expect(cards).to_have_count(3)
    # Keep both targets in the narrow viewport before pressing the mouse.
    cards.first.evaluate("el => el.scrollIntoView({block: 'start'})")
    cards.nth(0).locator('.media-grip').drag_to(cards.nth(2))
    images = page.locator('.media-grid img')
    expect(images.nth(0)).to_have_attribute('src',f'/api/v1/developer/assets/{game}/{a}')
    expect(images.nth(1)).to_have_attribute('src',f'/api/v1/developer/assets/{game}/{c}')
    expect(images.nth(2)).to_have_attribute('src',f'/api/v1/developer/assets/{game}/{b}')
    with page.expect_file_chooser() as picker:
        page.get_by_role('button', name='Замінити · Іконка гри').click()
    picker.value.set_files(dict(name='icon.png',mimeType='image/png',buffer=b'fixture'))
    expect(page.get_by_role('button', name='Замінити · Іконка гри')).to_be_enabled()
    assert uploads == [game,'screen2','screen4','icon']
    with page.expect_file_chooser() as picker:
        page.get_by_role('button', name='Замінити · Обкладинка').click()
    picker.value.set_files(dict(name='cover.png',mimeType='image/png',buffer=b'fixture'))
    expect(page.get_by_role('button', name='Замінити · Обкладинка')).to_be_enabled()
    assert uploads[-1]=='cover'
    page.get_by_role('button',name='Замінити · Скріншот 1').evaluate("""button=>{
      const dt = new DataTransfer()
      dt.items.add(new File(['pixels'],'replacement.png',{type:'image/png'}))
      button.dispatchEvent(new DragEvent('drop',{dataTransfer:dt,bubbles:true}))
    }""")
    expect(page.get_by_role('button',name='Замінити · Скріншот 1')).to_be_enabled()
    assert uploads[-1]=='screen1'
    page.once('dialog',lambda dialog:dialog.accept())
    page.get_by_role('button',name='Видалити · Скріншот 2').click()
    expect(images).to_have_count(2)
    expect(images.nth(1)).to_have_attribute('src',f'/api/v1/developer/assets/{game}/{b}')
    expect(banner).to_be_visible()
    game_icon = page.locator('.dev-game-icon')
    remove_icon = page.get_by_role('button',name='Видалити · Іконка гри')
    expect(remove_icon).to_have_css('opacity','0')
    game_icon.hover()
    expect(remove_icon).to_have_css('opacity','1')
    icon_box, remove_box = game_icon.bounding_box(), remove_icon.bounding_box()
    assert remove_box['x'] > icon_box['x'] + icon_box['width']/2
    assert remove_box['y'] < icon_box['y'] + icon_box['height']/2
    banner.hover()
    expect(remove_icon).to_have_css('opacity','0')
    page.keyboard.press('Tab')
    page.get_by_role('button',name='Замінити · Іконка гри').focus()
    expect(remove_icon).to_have_css('opacity','1')
    page.once('dialog',lambda dialog:dialog.accept())
    remove_icon.click()
    expect(page.get_by_role('button',name='Додати іконку гри')).to_be_visible()
    expect(page.locator('.dev-game-icon img')).to_have_count(0)
    browser.close()
print('ok   bilingual draft switch and save, icon preview and upload, drop, multi-select, persistent screenshot order, responsive layout')
