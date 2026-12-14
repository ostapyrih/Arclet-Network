"""Disposable Compose and a sibling Arclet SDK. Exercise real CLI and web credentials."""
import json
import os
from pathlib import Path
import secrets
import sys
import tempfile
from multiprocessing import get_context
import time
from urllib import error, request

from identity import PORT, send
from playwright.sync_api import sync_playwright, expect

sys.path.insert(0, str(Path(__file__).resolve().parents[2]/'Arclet/sdk/tools'))
from service_sync import Project, header, merge

base = 'http://127.0.0.1:' + str(PORT)
key = secrets.token_hex(5)
game = 'sync-' + key


def api(path, body, cookie='', expected=200):
    req = request.Request(base+'/api/v1/developer/'+path, data=json.dumps(body).encode(),
                          headers={'Content-Type':'application/json','Cookie':cookie})
    try:
        with request.urlopen(req) as r:
            assert r.status == expected
            return json.load(r)
    except error.HTTPError as ex:
        assert ex.code == expected, ex.code


def exercise(directory):
    cookie = send('register',dict(nick='S'+key,password=secrets.token_hex(12)))['cookie']
    other = send('register',dict(nick='T'+key,password=secrets.token_hex(12)))['cookie']
    send('developer',dict(action='create',game=game,titleEN='Orbital Garden'),cookie=cookie)
    start = api('cli/start',{})
    send('developer',dict(action='cliApprove',code=start['code']),cookie=cookie)
    api('cli/poll',dict(ticket=start['ticket']))
    path = 'services/'+game
    api(path,{},other,404)
    api(path,dict(revision=0,services={'server':'evil'}),cookie,400)
    meta = directory/'game.json'
    meta.write_text(json.dumps(dict(id=game,name={'uk':'Сад'},services={'storage':True})))
    project = Project(directory,base,start['ticket'])
    project.state = directory/'state'
    with sync_playwright() as pw:
        browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'))
        page = browser.new_page()
        page.add_init_script("localStorage.setItem('arclet-language','uk')")
        name,value = cookie.split('=',1)
        page.context.add_cookies([dict(name=name,value=value,domain='127.0.0.1',path='/',secure=True)])
        page.goto(base+'/developer/games/'+game+'/?view=services')
        switch = page.get_by_role('switch')
        expect(switch).to_be_enabled()
        for tab in ['matches','runtime','cloud','awards','storage']:
            page.locator(f'a[href="#{tab}"]').click()
            expect(page.locator('.svc-switch h3')).to_have_text(page.locator(f'a[href="#{tab}"]').inner_text().strip())
            page.locator('.svc-data summary').click()
            for width in [360,1280]:
                page.set_viewport_size(dict(width=width,height=920))
                assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'), tab
            if os.getenv('ARCLET_SCREENSHOTS'):
                page.screenshot(path='/tmp/services-'+tab+'.png',full_page=True)
        project.sync()
        expect(switch).to_be_checked(timeout=9000)
        api(path,dict(revision=0,services={'cloud':True}),cookie,409)
        page.locator('a[href="#cloud"]').click()
        switch.click()
        expect(switch).to_be_checked()
        data=json.loads(meta.read_text())
        data['services']['storage']=False
        meta.write_text(json.dumps(data))
        watcher=get_context('spawn').Process(target=project.watch)
        watcher.start()
        try:
            for _ in range(90):
                time.sleep(.1)
                if json.loads(meta.read_text())['services'].get('cloud'):
                    break
        finally:
            watcher.terminate()
            watcher.join()
        data=json.loads(meta.read_text())
        assert data['services']==dict(storage=False,cloud=True) and data['name']=={'uk':'Сад'}
        assert api(path,{},cookie)['services']==data['services']
        header(data,directory)
        assert 'ARCLET_SERVICE_CLOUD 1' in (directory/'arclet_services.h').read_text()
        data.update(server="server/demo.cpp", achievements=[dict(id="five",goal=5,title="Five")])
        meta.write_text(json.dumps(data))
        project.sync()
        assert api(path,{},cookie)['services']==dict(matches=True,runtime=True,awards=True,storage=False,cloud=True)
        assert json.loads(meta.read_text())['server']=='server/demo.cpp'
        browser.close()
    try:
        merge({'cloud':True},{'cloud':False},{})
    except ValueError:
        pass
    else:
        raise AssertionError('first sync overwrote conflicting flags')


if __name__=='__main__':
    with tempfile.TemporaryDirectory() as tmp:
        exercise(Path(tmp))
    print('ok   empty project, five services, live SDK and browser sync, owner access, conflicts')
