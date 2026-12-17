"""Disposable Compose and a sibling Arclet SDK. Exercise real CLI and web credentials."""
import json
from unittest.mock import patch
from services import sql
import base64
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

arclet = Path(os.environ.get("ARCLET_OS", Path(__file__).resolve().parents[2] / "Arclet"))
if (arclet / "toolchain.lock.json").is_file():
    try:
        from arclet_cli.project_sync import Images, image_key
        from arclet_cli.service_sync import Project, merge
    except ModuleNotFoundError as e:
        if e.name not in ("arclet_cli", "arclet_sdk"):
            raise
        raise SystemExit("Install the released Arclet CLI and SDK manager in this test environment.") from e
    sys.path.insert(0, str(arclet / "os/tools"))
    from pinned_tools import released_module
    header = released_module("sdk", "sdk/tools/services.py").header
else:
    # Let the Network change land before the OS removes the old helpers.
    sys.path.insert(0, str(arclet / "sdk/tools"))
    from project_sync import Images, image_key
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
    api(path,dict(revision=0,services={'storage':True}),cookie,400)
    meta = directory/'game.json'
    meta.write_text(json.dumps(dict(id=game,name={'uk':'Сад'},services={'runtime':True})))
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
        for tab in ['matches','runtime','awards']:
            page.locator(f'a[href="#{tab}"]').click()
            expect(page.locator('.svc-switch h3')).to_have_text(page.locator(f'a[href="#{tab}"]').inner_text().strip())
            page.locator('.svc-data summary').click()
            for width in [360,1280]:
                page.set_viewport_size(dict(width=width,height=920))
                assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'), tab
            if os.getenv('ARCLET_SCREENSHOTS'):
                page.screenshot(path='/tmp/services-'+tab+'.png',full_page=True)
        project.sync()
        expect(page.locator('a[href="#storage"]')).to_have_count(0)
        assert api(path,{},cookie)['services']['runtime'] is True
        api(path,dict(revision=0,services={'matches':True}),cookie,409)
        page.locator('a[href="#matches"]').click()
        switch.click()
        expect(switch).to_be_checked()
        page.locator('.match-options button[type=submit]').click()
        expect(page.locator('.match-options [role=status]')).to_be_visible()
        data=json.loads(meta.read_text())
        data['services']['runtime']=False
        meta.write_text(json.dumps(data))
        watcher=get_context('spawn').Process(target=project.watch)
        watcher.start()
        try:
            for _ in range(90):
                time.sleep(.1)
                if json.loads(meta.read_text())['services'].get('matches'):
                    break
        finally:
            watcher.terminate()
            watcher.join()
        data=json.loads(meta.read_text())
        assert data['services']==dict(runtime=False,matches=True) and data['name']=={'uk':'Сад','en':'Orbital Garden'}
        assert api(path,{},cookie)['services']==data['services']
        header(data,directory)
        assert 'ARCLET_SERVICE_MATCHES 1' in (directory/'arclet_services.h').read_text()
        data.update(server="server/demo.cpp", achievements=[dict(id="five",goal=5,title="Five")])
        meta.write_text(json.dumps(data))
        project.sync()
        assert api(path,{},cookie)['services']==dict(matches=True,runtime=False,awards=True)
        assert json.loads(meta.read_text())['server']=='server/demo.cpp'
        data=json.loads(meta.read_text())
        data.update(display=['mono','color'],requires=dict(buttons=['dpad','a'],axes=2),
                    uses=dict(features=['audio']),description=dict(en='A garden in space.'),
                    sessions=dict(max_players=8,player_create=True,relay=True,wasm=True,save=False))
        meta.write_text(json.dumps(data))
        project.sync()
        page.goto(base+'/developer/games/'+game+'/?view=services#matches')
        page.reload()
        expect(page.locator('[name=max_players]')).to_have_value('8')
        page.locator('[name=max_players]').fill('12')
        page.locator('[name=player_create]').uncheck()
        page.locator('.match-options button[type=submit]').click()
        expect(page.locator('.match-options [role=status]')).to_be_visible()
        data['sessions']['save']=True
        meta.write_text(json.dumps(data))
        project.sync()
        data=json.loads(meta.read_text())
        assert data['sessions']==dict(max_players=12,player_create=False,relay=True,wasm=True,save=True)
        page.goto(base+'/developer/games/'+game+'/?view=builds')
        page.locator('.release-help summary').click()
        expect(page.locator('.sdk-summary')).to_contain_text('DPAD')
        page.goto(base+'/developer/games/'+game+'/?view=listing')
        editor=page.locator('.listing-editor')
        save=editor.get_by_role('button',name='Зберегти лістинг')
        expect(save).to_have_count(0)
        expect(editor.get_by_text('A garden in space.',exact=True)).to_be_visible()
        editor.get_by_role('button',name='Українська').click()
        editor.get_by_role('button',name='Редагувати: Опис').click()
        editor.locator('textarea').fill('Орбітальний сад')
        editor.get_by_role('combobox',name='Категорія в магазині').click()
        page.get_by_role('option',name='Симулятор').click()
        expect(save).to_be_enabled()
        save.click()
        expect(page.locator('.dev-notice[role=status]')).to_be_visible()
        project.sync()
        assert json.loads(meta.read_text())['description']['uk']=='Орбітальний сад'
        browser.close()

    # Simulate private GitHub bytes only. The real server checks ownership, stage and revision.
    blobs={}
    def transfer(self,slot,blob=None):
        if blob is None:
            return blobs[slot]
        digest=image_key(blob)
        blobs[digest]=blob
        sql(f"INSERT INTO developer_sdk_images VALUES('{game}','{digest}') ON CONFLICT DO NOTHING")
        return digest.encode()
    with patch.object(Images,'transfer',transfer):
        png=base64.b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=')
        data=json.loads(meta.read_text())
        (directory/'one.png').write_bytes(png)
        (directory/'two.png').write_bytes(png+b'2')
        (directory/'icon.png').write_bytes(png+b'3')
        data.update(cover='one.png',icon='icon.png',screenshots=['one.png','two.png'])
        meta.write_text(json.dumps(data))
        project.sync()
        draft=api(path,{},cookie)['listing']
        assert draft['assets']['cover']==draft['assets']['screen1']==image_key(png)
        assert draft['assets']['icon']==image_key(png+b'3')
        send('developer',dict(game=game,action='swapScreens',code='screen1',text='screen2'),cookie=cookie)
        project.sync()
        assert json.loads(meta.read_text())['screenshots']==['two.png','one.png']
        clone=directory/'clone'
        clone.mkdir()
        (clone/'game.json').write_text(json.dumps(dict(id=game)))
        second=Project(clone,base,start['ticket'])
        second.state=clone/'state'
        second.sync()
        fresh=json.loads((clone/'game.json').read_text())
        assert (clone/fresh['screenshots'][0]).read_bytes()==png+b'2'
        send('developer',dict(game=game,action='removeAsset',code='screen1'),cookie=cookie)
        project.sync()
        assert json.loads(meta.read_text())['screenshots']==['one.png'] and (directory/'two.png').exists()
        send('developer',dict(game=game,action='swapScreens',code='icon',text='screen1'),cookie=cookie,expected=409)
        send('developer',dict(game=game,action='removeAsset',code='icon'),cookie=cookie)
        project.sync()
        meta_data=json.loads(meta.read_text())
        assert 'icon' not in meta_data and 'icon' not in api(path,{},cookie)['listing']['assets']
    try:
        merge({'matches':True},{'matches':False},{})
    except ValueError:
        pass
    else:
        raise AssertionError('first sync overwrote conflicting flags')


if __name__=='__main__':
    with tempfile.TemporaryDirectory() as tmp:
        exercise(Path(tmp))
    print('ok   empty project, four services, live SDK and browser sync, owner access, conflicts')
