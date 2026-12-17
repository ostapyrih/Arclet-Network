"""Owner draft UI on the real Services route, with only synthetic responses."""
import os
from pathlib import Path
from catalog_browser_fixture import use_v1_catalog
from playwright.sync_api import expect, sync_playwright

base = 'http://127.0.0.1:8787'
game = 'orbital-garden'
url = base + '/developer/games/' + game + '/?view=services#awards'
web = Path(__file__).resolve().parents[1] / 'web'
project = dict(game=game, title='Orbital Garden', owned=True)
config = dict(revision=3, services=dict(awards=True),
              manifest=dict(achievements=[dict(id='chests', title='Find treasure', goal=10)]),
              listing=dict(name={}, description={}, assets={}))
definitions = config['manifest']['achievements']

with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM', '/tmp/chromium'), args=['--no-sandbox'])
    for lang, width in [('en', 1280), ('uk', 320)]:
        drafts, writes, errors, publications = [], [], [], []
        mode = {'published_build': False}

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
                assert not r.request.post_data_json
                return r.fulfill(json=config)
            if u.endswith('/id/usage'):
                parent = dict(Environment='Production', Services=dict(
                    achievements=2, releases=[], versions=[], usageMonth=r.request.post_data_json['code']))
                return r.fulfill(json=dict(usage=[parent]))
            if u.endswith('/developer/achievement-publication/'+game):
                if not mode['published_build']:
                    return r.fulfill(status=404)
                if r.request.method=='POST':
                    b=r.request.post_data_json
                    assert b==dict(review_id=55,build_sha512='a'*128,publication_revision=0,draft_revisions={'chests': 1})
                    if mode.get('wrong_goal'):
                        return r.fulfill(status=409,body='existing achievement ID has a different goal; use a new ID')
                    publications.append(b)
                    return r.fulfill(json={'publication_revision': 1})
                return r.fulfill(json=dict(review_id=55,build_sha512='a'*128,version=257,
                                           publication_revision=0,declarations=definitions))
            if u.endswith('/developer/achievement-drafts/'+game):
                if r.request.method=='POST':
                    d=r.request.post_data_json
                    assert d['code']=='chests' and d['goal']==10 and d['revision']==len(writes)
                    assert 'publish' not in d and 'progress' not in d
                    writes.append(d)
                    drafts[:]=[dict(d, revision=len(writes), has_icon=False)]
                    return r.fulfill(json=drafts[0])
                return r.fulfill(json=dict(declarations=definitions, drafts=drafts))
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
        button('Set up','Налаштувати').click()
        area.get_by_label(word('Display name','Назва')).fill('Discard this')
        button('Cancel','Скасувати').click()
        assert not writes
        button('Set up','Налаштувати').click()
        area.get_by_label(word('Display name','Назва')).fill('Synthetic Explorer')
        area.get_by_label(word('Secret until earned','Секретне до здобуття')).check()
        expect(p.locator('.award-draft-preview')).not_to_contain_text('Synthetic Explorer')
        button('Earned','Здобуто').click()
        expect(p.locator('.award-draft-preview')).to_contain_text('Synthetic Explorer')
        expect(p.locator('.award-draft-preview')).to_contain_text('10 / 10')
        button('Locked','Закрито').click()
        expect(p.locator('.award-draft-preview')).not_to_contain_text('Synthetic Explorer')
        button('Save draft','Зберегти чернетку').click()
        expect(area.locator('[role=status]')).to_contain_text('chests')
        assert len(writes)==1 and writes[0]['secret']
        p.reload()
        button('Edit','Редагувати').click()
        expect(area.get_by_label(word('Display name','Назва'))).to_have_value('Synthetic Explorer')
        button('Українська','Українська').click()
        area.get_by_label(word('Display name','Назва')).fill('Мандрівник')
        expect(p.locator('.award-draft-preview')).not_to_contain_text('Мандрівник')
        button('Earned','Здобуто').click()
        expect(p.locator('.award-draft-preview')).to_contain_text('Мандрівник')
        assert p.evaluate('document.documentElement.scrollWidth <= innerWidth'), (lang,width)
        button('Cancel','Скасувати').click()
        mode['published_build']=True
        p.reload()
        button('Review publication','Перевірити публікацію').click()
        assert not publications
        button('Cancel','Скасувати').click()
        assert not publications
        button('Review publication','Перевірити публікацію').click()
        mode['wrong_goal']=True
        button('Publish presentation','Опублікувати оформлення').click()
        expect(area).to_contain_text(word('different goal','Ціль досягнення відрізняється'))
        assert not publications
        mode['wrong_goal']=False
        button('Review publication','Перевірити публікацію').click()
        button('Publish presentation','Опублікувати оформлення').click()
        expect(area).to_contain_text(word('Presentation published.','Оформлення опубліковано.'))
        assert len(publications)==1
        assert not errors, errors
        p.close()
    browser.close()
    print('Achievement draft Services route, EN desktop + UK 320px, cancellation, preview secrecy, persistence passed')
