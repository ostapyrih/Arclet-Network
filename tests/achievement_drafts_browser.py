"""Owner draft UI on the real Services route, with only synthetic responses."""
import os
from urllib.parse import parse_qs,urlparse
from pathlib import Path
from catalog_browser_fixture import use_v1_catalog
from playwright.sync_api import expect, sync_playwright

base = 'http://127.0.0.1:8787'
game = 'orbital-garden'
url = base + '/developer/games/' + game + '/?view=services#awards'
web = Path(__file__).resolve().parents[1] / 'web'
project = dict(game=game, title='Orbital Garden', owned=True)
config = dict(revision=3, services=dict(awards=True),
              manifest=dict(achievements=[dict(id='chests', title='Find treasure', goal=10),
                                          dict(id='arrival', title='First arrival', goal=1)]),
              listing=dict(name={}, description={}, assets={}))
definitions = config['manifest']['achievements']

with sync_playwright() as pw:
    for lang, width in [('en', 1280), ('uk', 320)]:
        browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM', '/tmp/chromium'), args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
        drafts, writes, errors, publications = [], [], [], []
        mode = {'published_build': False}
        cfg = {**config, 'services': dict(config['services'])}
        flag_writes = []
        stats_reads = []

        def route(r):
            u = r.request.url
            if u.startswith(base + '/developer/'):
                return r.fulfill(path=web/'index.html')
            if u in (base+'/id/app.js', base+'/id/app.css'):
                return r.fulfill(path=web/'dist'/u.split('/')[-1])
            if u.endswith('/id/me'):
                return r.fulfill(json={'nick':'Sample'})
            if u.endswith('/id/developer'):
                body = r.request.post_data_json
                data = [project] if body['action']=='list' else dict(project, assets={}, builds=[], submissions=[], testers=[])
                return r.fulfill(json=dict(developer=data))
            if u.endswith('/developer/services/'+game):
                body = r.request.post_data_json
                if body:
                    assert body==dict(revision=3,services=dict(awards=False)),body
                    flag_writes.append(body)
                    cfg.update(revision=4,services=dict(awards=False))
                return r.fulfill(json=cfg)
            if u.endswith('/id/usage'):
                stats_reads.append(True)
                req=r.request.post_data_json
                realm=req.get('environment')
                parent=dict(Game=game,Environment='Production',Realm=realm,Services=dict(
                    achievements=None,releases=[],versions=[],usageMonth=req.get('code'),
                    scope=dict(achievements='drafts' if realm=='development' else 'store')))
                return r.fulfill(json=dict(usage=[parent]))
            if urlparse(u).path.endswith('/developer/achievement-publication/'+game):
                assert parse_qs(urlparse(u).query)=={'environment':['production']}
                if not mode['published_build']:
                    return r.fulfill(status=404)
                if r.request.method=='POST':
                    b=r.request.post_data_json
                    assert b==dict(review_id=55,build_sha512='a'*128,publication_revision=0,draft_revisions={'chests': 1})
                    if mode.get('wrong_goal'):
                        return r.fulfill(status=409,body='existing achievement ID has a different goal; use a new ID')
                    publications.append(b)
                    return r.fulfill(json={'publication_revision': 1})
                presentation = {'chests': {'name_en':'Find treasure', 'name_uk':'Find treasure',
                                               'description_en':'This is from the Store release.',
                                               'description_uk':'Це опис зі збірки Store.',
                                               'has_icon':True}} if mode.get('published_art') else {}
                return r.fulfill(json=dict(review_id=55,build_sha512='a'*128,version=257,
                                           publication_revision=0,declarations=definitions,presentation=presentation,
                                           can_publish=not mode.get('sdk_empty') and not publications))
            if urlparse(u).path.endswith('/developer/achievement-drafts/'+game):
                assert parse_qs(urlparse(u).query)=={'environment':['development']}
                if r.request.method=='POST':
                    d=r.request.post_data_json
                    assert d['code']=='chests' and d['goal']==10 and d['revision']==len(writes)
                    assert 'publish' not in d and 'progress' not in d
                    writes.append(d)
                    drafts[:]=[dict(d, revision=len(writes), has_icon=False)]
                    return r.fulfill(json=drafts[0])
                if mode.get('sdk_error'):
                    return r.fulfill(status=503)
                return r.fulfill(json=dict(declarations=[] if mode.get('sdk_empty') else definitions,
                                           drafts=[] if mode.get('sdk_empty') else drafts))
            return r.fulfill(status=404, body='')

        p=browser.new_page(viewport=dict(width=width,height=850))
        p.add_init_script(f'localStorage.setItem("arclet-language","{lang}")')
        p.route('**/*',route)
        use_v1_catalog(p)
        p.on('pageerror',lambda e: errors.append(str(e)))
        p.goto(url)
        area=p.locator('.award-drafts')
        word=lambda en,uk: en if lang=='en' else uk
        def button(en,uk):
            return area.get_by_role('button',name=word(en,uk),exact=True)
        expect(area).to_contain_text(word('Publish is unavailable','Публікація стане доступною'))
        realm=p.get_by_role('combobox',name=word('Services environment','Середовище сервісів'))
        def choose(label):
            realm.click()
            p.get_by_role('listbox',name=word('Services environment','Середовище сервісів')).get_by_role('option',name=label,exact=True).click()
            expect(realm).to_contain_text(label)
        choose('Development')
        toggle=area.get_by_role('switch',name=word('In the next build','У наступній збірці'))
        expect(toggle).to_have_attribute('aria-checked','true')
        toggle.click()
        expect(toggle).to_have_attribute('aria-checked','false')
        assert not flag_writes
        button('Save','Зберегти').click()
        expect(button('✓ Saved','✓ Збережено')).to_have_attribute('data-success','true')
        assert len(flag_writes)==1
        expect(p.locator('.award-entry')).to_have_count(2)
        p.locator('.award-entry').nth(1).click()
        expect(p.locator('.award-draft-form h4')).to_have_text('First arrival')
        p.locator('.award-entry').first.click()
        button('English','English').click()
        area.get_by_label(word('Display name','Назва')).fill('Discard this')
        expect(p.locator('.award-entry').nth(1)).to_be_disabled()
        expect(button('Refresh','Оновити')).to_be_disabled()
        button('Cancel','Скасувати').click()
        assert not writes
        expect(p.locator('.award-entry').nth(1)).to_be_enabled()
        usage_before = len(stats_reads)
        button('Refresh','Оновити').click()
        expect(button('Refresh','Оновити')).to_be_enabled()
        assert len(stats_reads)>usage_before
        button('English','English').click()
        area.get_by_label(word('Display name','Назва')).fill('Synthetic Explorer')
        area.get_by_role('switch',name=word('Hide until earned','Приховувати до здобуття')).click()
        button('Preview','Перегляд').click()
        expect(p.locator('.award-draft-preview')).not_to_contain_text('Synthetic Explorer')
        button('After earning','Після здобуття').click()
        expect(p.locator('.award-draft-preview')).to_contain_text('Synthetic Explorer')
        expect(p.locator('.award-draft-preview')).to_contain_text('10 / 10')
        button('Before earning','До здобуття').click()
        expect(p.locator('.award-draft-preview')).not_to_contain_text('Synthetic Explorer')
        button('Presentation','Оформлення').click()
        button('Save draft','Зберегти чернетку').click()
        expect(p.locator('.award-draft-form button[type=submit]')).to_have_attribute('data-success','true')
        assert len(writes)==1 and writes[0]['secret']
        p.reload()
        button('English','English').click()
        expect(area.get_by_label(word('Display name','Назва'))).to_have_value('Synthetic Explorer')
        button('Українська','Українська').click()
        area.get_by_label(word('Display name','Назва')).fill('Мандрівник')
        button('Preview','Перегляд').click()
        expect(p.locator('.award-draft-preview')).not_to_contain_text('Мандрівник')
        button('After earning','Після здобуття').click()
        expect(p.locator('.award-draft-preview')).to_contain_text('Мандрівник')
        assert p.evaluate('document.documentElement.scrollWidth <= innerWidth'), (lang,width)
        button('Cancel','Скасувати').click()
        mode['published_build']=True
        choose('Production (Store)')
        expect(button('Review appearance changes','Переглянути зміни оформлення')).to_be_visible()
        if output := os.getenv('AWARDS_SCREENSHOTS'):
            p.screenshot(path=Path(output)/f'achievements-{lang}-{width}.png',full_page=True)
        button('Review appearance changes','Переглянути зміни оформлення').click()
        assert not publications
        expect(area.get_by_role('dialog')).to_be_visible()
        p.keyboard.press('Escape')
        expect(area.get_by_role('dialog')).to_be_hidden()
        assert not publications
        button('Review appearance changes','Переглянути зміни оформлення').click()
        mode['wrong_goal']=True
        button('Publish presentation','Опублікувати оформлення').click()
        expect(area).to_contain_text(word('different goal','Ціль досягнення відрізняється'))
        assert not publications
        mode['wrong_goal']=False
        button('Review appearance changes','Переглянути зміни оформлення').click()
        button('Publish presentation','Опублікувати оформлення').click()
        expect(area).to_contain_text(word('Presentation published','Оформлення опубліковано'))
        assert len(publications)==1
        mode['sdk_empty']=True
        mode['published_art']=True
        p.reload()
        expect(p.locator('.award-entry')).to_have_count(0)
        expect(area.locator('.award-work')).to_have_count(0)
        release=p.locator('.award-store')
        expect(release.get_by_role('heading')).to_have_text(word('Achievements in Store','Досягнення у Store'))
        expect(release.locator('li strong')).to_have_text(['Find treasure','First arrival'])
        expect(release.locator('li code')).to_have_text(['chests','arrival'])
        expect(release.locator('li').first).to_contain_text(word('This is from the Store release.','Це опис зі збірки Store.'))
        expect(release.locator('li').nth(1)).to_contain_text(word('No published description','Опис ще не опубліковано'))
        expect(release.locator('li img')).to_have_attribute('src', f'/api/v1/developer/achievement-publication/{game}/chests/icon?environment=production&r=0')
        assert round(release.locator('.award-icon').first.bounding_box()['width']) == 32
        button('Large icons','Великі іконки').click()
        assert round(release.locator('.award-icon').first.bounding_box()['width']) == 64
        expect(release.locator('li').first).to_contain_text(word('Goal: 10','Ціль: 10'))
        expect(release).not_to_contain_text('Synthetic Explorer')
        assert p.evaluate('document.documentElement.scrollWidth <= innerWidth'), (lang,width)
        mode['sdk_error']=True
        p.reload()
        expect(release.locator('li')).to_have_count(2)
        expect(button('No changes to publish','Немає змін для публікації')).to_be_disabled()
        assert len(publications)==1
        assert not errors, errors
        p.close()
        browser.close()
    print('Achievement draft Services route, EN desktop + UK 320px, cancellation, preview secrecy, persistence passed')
