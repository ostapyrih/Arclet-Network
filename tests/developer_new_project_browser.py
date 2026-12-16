"""New project flow rendered by the production SPA using a disposable API fixture."""
import os
from pathlib import Path
from urllib.parse import urlparse
from playwright.sync_api import expect, sync_playwright

base = 'http://127.0.0.1:8787'
web = Path(__file__).resolve().parents[1] / 'web'
project_path = '/developer/new/'
pending, creates, projects, page_errors = [], [], {}, []


def mock(route):
    url = route.request.url
    path = urlparse(url).path
    if not url.startswith(base+'/'):
        return route.abort()
    if path.startswith('/developer/'):
        return route.fulfill(path=web/'index.html')
    if path in ('/id/app.js', '/id/app.css'):
        return route.fulfill(path=web/'dist'/path.split('/')[-1])
    if path == '/api/v1/id/me':
        return route.fulfill(json={'nick':'Example'})
    if path == '/api/v1/id/developer':
        data = route.request.post_data_json
        if data['action'] == 'create':
            creates.append(data)
            pending.append(route)
            return
        if data['action'] == 'list':
            return route.fulfill(json={'developer':list(projects.values())})
        if data['action'] == 'get':
            project = projects[data['game']]
            return route.fulfill(json={'developer':dict(project,assets={},builds=[],submissions=[],testers=[],
                listing_review_allowed=False,listing_has_changes=False)})
    if path.startswith('/api/v1/developer/services/'):
        return route.fulfill(json=dict(revision=0,manifest={},listing=dict(name={},description={},assets={}),services={}))
    return route.fulfill(status=404,body='')


with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page = browser.new_page(viewport=dict(width=1280,height=900),has_touch=True)
    page.set_default_timeout(5000)
    page.route('**/*',mock)
    page.on('pageerror',lambda error:page_errors.append(str(error)))
    page.goto(base+project_path)
    for lang,heading,title_label,game_label,add_desc,desc_label,cta,back,overview in [
        ('en','New project','English title','Game ID','Add description','English description',
         'Create project','All projects','Overview'),
        ('uk','Новий проєкт','Назва англійською','ID гри','Додати опис','Опис англійською',
         'Створити проєкт','Усі проєкти','Огляд')
    ]:
        page.evaluate("lang=>localStorage.setItem('arclet-language',lang)",lang)
        for width in (320,390,1280):
            page.set_viewport_size(dict(width=width,height=890))
            page.goto(base+project_path)
            expect(page.get_by_role('heading',level=1)).to_have_text(heading)
            expect(page.get_by_role('link',name=back,exact=True)).to_have_attribute('href','/developer/')
            submit = page.get_by_role('button',name=cta,exact=True)
            expect(submit).to_have_count(1)
            assert submit.bounding_box()['height'] >= 44
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'), (lang,width)
            title, game = page.get_by_label(title_label,exact=True), page.get_by_label(game_label,exact=True)
            expect(title).to_have_value('')
            expect(game).to_have_value('')
            expect(page.get_by_label(desc_label,exact=True)).not_to_be_visible()
            title.fill('Moon Drift')
            expect(game).to_have_value('moon-drift')
            if os.getenv('ARCLET_NEW_PROJECT_SCREENSHOTS'):
                page.screenshot(path=f'/tmp/arclet-new-project-built-{lang}-{width}.png',full_page=True)

        title.fill('Місяць')
        expect(game).to_have_value('')
        title.fill('Dérive 2')
        expect(game).to_have_value('derive-2')
        game.fill('use_my-id2')
        title.fill('Moon Drift')
        expect(game).to_have_value('use_my-id2')
        expected_attempts = len(creates)
        title.fill('і'*49)  # 98 UTF-8 bytes, not 49.
        game.fill('A'*28)
        game.press('Enter')
        expect(title).to_be_focused()
        expect(title).to_have_attribute('aria-invalid','true')
        expect(game).to_have_attribute('aria-invalid','true')
        expect(page.locator('#create-title-error')).to_contain_text('96')
        expect(page.locator('#create-id-error')).to_contain_text('1–27')
        expect(game).to_have_value('A'*28)  # Invalid input is not silently truncated.
        assert len(creates) == expected_attempts
        title.fill('і'*48)
        game.fill('moon-drift-'+lang)
        summary = page.locator('summary').filter(has_text=add_desc)
        summary.press('Enter')
        desc = page.get_by_label(desc_label,exact=True)
        expect(desc).to_be_visible()
        desc.fill('і'*2001)
        summary.press('Enter')  # Closed, but still validated and re-opened on submit.
        expect(desc).not_to_be_visible()
        submit.click()
        expect(desc).to_be_focused()
        expect(desc).to_have_attribute('aria-invalid','true')
        assert len(creates) == expected_attempts
        desc.fill('і'*2000)

        def start_submit(keyboard=False):
            if keyboard:
                game.press('Enter')
            else:
                submit.click()
            expect(page.locator('.new-project button[type=submit]')).to_be_disabled()
            expect(title).to_be_disabled()
            for _ in range(100):
                if pending:
                    return
                page.wait_for_timeout(20)
            raise AssertionError('The fixture did not receive the create request.')

        start_submit(keyboard=True)
        assert len(creates) == expected_attempts+1
        page.locator('.new-project form').evaluate('form=>form.requestSubmit()')
        assert len(creates) == expected_attempts+1, creates
        pending.pop(0).fulfill(status=409,json={})
        expect(game).to_be_focused()
        expect(game).to_have_attribute('aria-invalid','true')
        expect(game).to_have_value('moon-drift-'+lang)
        expect(title).to_have_value('і'*48)
        expect(desc).to_have_value('і'*2000)
        expect(page).to_have_url(base+project_path)

        game.fill('moon-drift-demo-'+lang)
        start_submit()
        pending.pop(0).fulfill(status=503,json={})
        expect(page.locator('.new-project [role=alert]')).to_be_focused()
        expect(desc).to_have_value('і'*2000)
        expect(page).to_have_url(base+project_path)

        start_submit()
        data = creates[-1]
        assert data == dict(action='create',game='moon-drift-demo-'+lang,titleEN='і'*48,
                            descriptionEN='і'*2000,text='',detail='')
        projects[data['game']] = dict(game=data['game'],title=data['titleEN'],owned=True)
        pending.pop(0).fulfill(json={})
        expect(page).to_have_url(base+'/developer/games/'+data['game']+'/')
        expect(page.get_by_role('heading',name=data['titleEN'],exact=True)).to_be_visible()
        expect(page.get_by_role('link',name=overview,exact=True)).to_have_attribute('aria-current','page')
        assert len(creates) == expected_attempts+3
    assert not page_errors, page_errors
    browser.close()
    print('ok  new project: EN/UK mobile & desktop, edited ID, byte limits, focus, conflicts, failed request, deduplicated create and Overview')
