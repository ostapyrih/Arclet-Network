"""Browser fixtures through the production web entry point; no external writes."""
import os
from pathlib import Path
from catalog_browser_fixture import use_legacy_catalog
from playwright.sync_api import expect, sync_playwright

base = 'http://127.0.0.1:8787'
store = 'https://ostapyrih.github.io/Arclet-Store/'
web = Path(__file__).resolve().parents[1] / 'web'
requests = []
responses = {'catalog': 503, 'devices': 503, 'contacts': 503}
device = dict(number=1, name='Desk', owner=True, online=True, firmware='0.1.1', free=10240, games={}, queue=[])
product = dict(id='orbit', name={'en':'Orbit'}, description={'en':'A game'}, version='0.1.0',
               screenshots=['screens/a.png','screens/b.png'])

def route(r):
    url = r.request.url
    if url in (base+'/',base+'/id/',base+'/store/',base+'/store/#orbit',base+'/social/'):
        r.fulfill(path=web/'index.html')
    elif url in (base+'/id/app.js',base+'/id/app.css'):
        r.fulfill(path=web/'dist'/url.split('/')[-1])
    elif url == store+'catalog.json':
        requests.append('catalog')
        r.fulfill(status=responses['catalog'], json={'games':[product]}, headers={'access-control-allow-origin':'*'})
    elif url.startswith(store+'screens/'):
        r.fulfill(body='<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100"/>',content_type='image/svg+xml')
    elif url.startswith(base+'/api/v1/id/'):
        action = url.split('/')[-1]
        body = r.request.post_data_json
        requests.append((action,body))
        if action == 'me':
            r.fulfill(json={'nick':'Example'})
        elif action == 'devices':
            r.fulfill(status=responses['devices'],json={'devices':[device,dict(device,number=2,name='Travel')]})
        elif action == 'social':
            if body['action']=='contacts':
                r.fulfill(status=responses['contacts'],json={'items':[dict(nick='Friend',state='friend',avatar='1')]})
            elif body['action']=='profile':
                r.fulfill(json={'items':[dict(nick='Friend',state='friend',avatar='1')]})
            else:
                r.fulfill(json={'items':[]})
        else:
            r.fulfill(json={})
    else:
        r.fulfill(status=404)

with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page=browser.new_page(viewport=dict(width=360,height=740))
    page.set_default_timeout(5000)
    page.route('**/*',route)
    use_legacy_catalog(page)
    page.goto(base+'/store/')
    expect(page.locator('.arc-initial')).to_have_text('E')
    expect(page.get_by_role('alert')).to_contain_text('The catalog is unavailable.')
    responses.update(catalog=200,devices=200)
    page.get_by_role('button',name='Try again',exact=True).click()
    expect(page.get_by_role('heading',name='Orbit',exact=True).first).to_be_visible()
    page.get_by_role('link',name='About the game').click()
    thumbnail=page.locator('.screenshot-gallery a').first
    thumbnail.click()
    gallery=page.get_by_role('dialog',name='Orbit screenshots')
    expect(gallery).to_be_visible()
    expect(gallery.get_by_role('button',name='Close screenshot viewer')).to_be_focused()
    page.keyboard.press('ArrowRight')
    expect(gallery.get_by_role('status')).to_have_text('2 / 2')
    page.keyboard.press('Escape')
    expect(gallery).to_be_hidden()
    expect(thumbnail).to_be_focused()
    trigger=page.get_by_role('button',name='Install',exact=True)
    trigger.click()
    installs=page.get_by_role('dialog',name='Choose a console')
    expect(installs).to_be_visible()
    page.keyboard.press('Escape')
    expect(installs).to_be_hidden()
    expect(trigger).to_be_focused()
    assert not any(isinstance(r,tuple) and r[0]=='enqueue' for r in requests)
    trigger.click()
    installs.get_by_role('button',name='Install · Travel').click()
    expect(installs).to_be_hidden()
    assert ('enqueue',{'console':2,'game':'orbit','operation':'install'}) in requests

    responses['devices']=503
    page.goto(base+'/id/')
    expect(page.get_by_role('alert')).to_contain_text('Could not refresh the console list.')
    responses['devices']=200
    page.get_by_role('button',name='Try again').click()
    expect(page.get_by_role('heading',name='Desk')).to_be_visible()
    opener=page.get_by_role('button',name='Link a console')
    opener.click()
    link=page.get_by_role('dialog',name='Link a console')
    code=link.get_by_role('textbox',name='Console code')
    expect(code).to_be_focused()
    code.fill('deadbeef')
    page.keyboard.press('Escape')
    expect(link).to_be_hidden()
    expect(opener).to_be_focused()
    opener.click()
    expect(code).to_have_value('')
    code.fill('0123abcd')
    link.get_by_role('button',name='Confirm code').click()
    expect(page.get_by_role('dialog',name='Code confirmed')).to_be_visible()
    assert ('approve',{'code':'0123abcd'}) in requests
    link=page.get_by_role('dialog',name='Code confirmed')
    link.get_by_role('button',name='Close',exact=True).click()
    expect(opener).to_be_focused()
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')

    page.goto(base+'/social/')
    expect(page.get_by_role('alert')).to_contain_text('unavailable')
    responses['contacts']=200
    page.get_by_role('button',name='Try again').click()
    page.get_by_role('button',name='@Friend',exact=False).click()
    message=page.get_by_role('textbox',name='Message')
    message.fill('ї'+'🙂'*36)
    expect(page.get_by_role('alert')).to_contain_text('146/144')
    expect(message).to_have_accessible_description('146/144 bytes')
    expect(page.get_by_role('button',name='Send')).to_be_disabled()
    message.fill('🙂'*36)
    expect(page.get_by_role('button',name='Send')).to_be_enabled()
    assert not any(isinstance(r,tuple) and r[0]=='social' and r[1]['action']=='send' for r in requests)
    browser.close()
print('ok: Store retry, screenshot navigation, install chooser, console link, contacts retry, chat byte limit')
