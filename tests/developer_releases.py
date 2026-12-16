"""Developer Console Overview/Builds on a disposable migrated local server."""
import os
import secrets
from pathlib import Path

from identity import PORT, send
from catalog_browser_fixture import use_legacy_catalog
from playwright.sync_api import expect, sync_playwright
from services import sql

suffix = secrets.token_hex(5)
game = 'release-' + suffix
nick = 'Owner' + suffix
tester = 'Tester' + suffix
owner_cookie = send('register', dict(nick=nick, password=secrets.token_hex(12)))['cookie']
tester_cookie = send('register', dict(nick=tester, password=secrets.token_hex(12)))['cookie']
send('developer', dict(action='create', game=game, titleEN='Orbital Garden'), cookie=owner_cookie)
send('developer', dict(action='invite', game=game, text=tester), cookie=owner_cookie)
original = '0' * 128
older, newer, future = (char * 128 for char in 'abc')
shot1, shot2 = (char * 128 + '.png' for char in 'de')
sql(f"""UPDATE developer_projects SET genre='simulation',assets='{{"screen1":"{shot1}","screen2":"{shot2}"}}' WHERE game='{game}';
        INSERT INTO developer_reviewers SELECT id FROM accounts WHERE nick='{nick}';
        INSERT INTO developer_builds(project,sha512,version,bytes,architectures,original_release)
          VALUES('{game}','{original}',256,62000,'ESP32 / S3',true);
        INSERT INTO developer_builds(project,sha512,version,bytes,architectures) VALUES
            ('{game}','{older}',257,64000,'ESP32 / S3'),
            ('{game}','{newer}',258,68000,'ESP32 / S3'),
            ('{game}','{future}',259,72000,'ESP32 / S3');
        INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets,status,genre)
          VALUES('{game}','{older}','','','Orbital Garden','','{{"screen1":"{shot1}","screen2":"{shot2}"}}','published','simulation');
        INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets,status,genre)
          VALUES('{game}','{newer}','','','Orbital Garden','','{{"screen1":"{shot1}","screen2":"{shot2}"}}','review','simulation');""")
base = f'http://127.0.0.1:{PORT}'
project = f'{base}/developer/games/{game}/'
catalog = 'https://ostapyrih.github.io/Arclet-Store/catalog.json'
cover = 'https://ostapyrih.github.io/Arclet-Store/games/orbital-garden/store-cover.svg'
fixture_art = os.getenv('ARCLET_TEST_COVER')
art = Path(fixture_art).read_text() if fixture_art else '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 16"><rect width="32" height="16" fill="#314442"/></svg>'

with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page = browser.new_page()
    page.add_init_script("localStorage.setItem('arclet-language','en')")
    page.set_default_timeout(6000)
    page.route(catalog,lambda route:route.fulfill(json={'games':[dict(id=game,version='0.1.1',cover=cover)]},
        headers={'access-control-allow-origin':'*'}))

    page.route(cover,lambda route:route.fulfill(content_type='image/svg+xml',body=art))
    page.route('**/api/v1/developer/assets/**',lambda route:route.fulfill(content_type='image/svg+xml',body=art))

    def login(cookie):
        name, value = cookie.split('=', 1)
        page.context.clear_cookies()
        page.context.add_cookies([dict(name=name,value=value,domain='127.0.0.1',path='/',secure=True)])

    def check_build_actions():
        # Testers see published flags but never the owner's private review history.
        for digest, label in ((original,'Previous release'),(older,'In Store')):
            release=page.locator('#build-'+digest)
            expect(release.locator('.release-chip')).to_have_text(label)
            expect(release.locator('.dev-test')).to_have_count(0)
            expect(release.locator('a[href^="/api/v1/developer/builds/"]')).to_have_count(1)
        for digest in (newer,future):
            expect(page.locator('#build-'+digest+' .dev-test')).to_have_count(1)

    login(owner_cookie)
    use_legacy_catalog(page)
    page.goto(base+'/developer/')
    expect(page.get_by_role('link',name='Review queue')).to_be_visible()
    page.get_by_role('link',name='Orbital Garden',exact=False).click()
    expect(page.get_by_role('link',name='Overview')).to_have_attribute('aria-current','page')
    expect(page.locator('.release-main-text').first).to_have_text('v0.1.1')
    expect(page.locator('.release-focus')).to_contain_text('v0.1.2')
    expect(page.locator('.release-board')).to_contain_text('No saved changes to submit.')
    expect(page.get_by_role('button',name='Submit for review')).to_have_count(0)

    screenshots=os.getenv('ARCLET_RELEASE_SCREENSHOTS')
    for width in (1280,360):
        page.set_viewport_size(dict(width=width,height=850))
        for view in ('overview','builds'):
            page.goto(project+('' if view=='overview' else '?view=builds'))
            expect(page.locator('.release-card').first).to_be_visible()
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'), (view,width)
            if screenshots:
                page.screenshot(path=str(Path(screenshots)/f'arclet-dev-{view}-verified-{width}.png'),full_page=True)

    page.goto(project)
    page.get_by_role('link',name='View submission',exact=False).click()
    check_build_actions()
    waiting=page.locator('#build-'+newer)
    expect(waiting).to_have_attribute('open','')
    expect(waiting.locator('.release-chip')).to_have_text('In review')
    expect(waiting.get_by_role('button',name='Submit for review')).to_have_count(0)
    waiting.locator('.dev-test summary').click()
    expect(waiting.get_by_role('link',name='Link a console you own')).to_be_visible()
    expect(waiting.get_by_role('link',name='Download')).to_have_attribute('href',f'/api/v1/developer/builds/{game}/{newer}')

    uploads=[]
    def fake_upload(route):
        uploads.append(route.request.post_data_buffer)
        route.fulfill(status=200,json={})
    page.route(f'**/api/v1/developer/builds/{game}',fake_upload)
    page.locator('#build-upload input[type=file]').set_input_files(dict(name='test.arc',mimeType='application/octet-stream',buffer=b'fixture'))
    expect(page.get_by_role('status').get_by_text('Build uploaded.')).to_be_visible()
    assert uploads==[b'fixture']
    page.locator('.release-help summary').click()
    expect(page.locator('.release-help')).to_contain_text('./arclet services')

    sql(f"""UPDATE developer_submissions SET status='changes',comment='Adjust the menu'
             WHERE project='{game}' AND sha512='{newer}';""")
    page.get_by_role('button',name='Refresh',exact=True).first.click()
    expect(waiting.locator('.release-chip')).to_have_text('Changes requested')
    expect(waiting).to_contain_text('Adjust the menu')
    expect(waiting.get_by_role('button',name='Submit for review')).to_be_enabled()
    waiting.get_by_role('button',name='Submit for review').click()
    expect(waiting.locator('.release-chip')).to_have_text('In review')

    page.goto(project+'?view=listing')
    expect(page.locator('.listing-review-bar')).to_be_visible()
    expect(page.get_by_role('button',name='Submit listing for review')).to_have_count(0)
    public=page.locator('.media-cover img')
    expect(public).to_have_attribute('src',cover)
    sql(f"UPDATE developer_submissions SET status='changes' WHERE project='{game}' AND status='review'")
    page.reload()
    expect(page.locator('.listing-review-bar .release-chip')).to_have_text('No changes')
    expect(page.get_by_role('button',name='Submit listing for review')).to_have_count(0)
    if screenshots:
        for width in (1120,390):
            page.set_viewport_size(dict(width=width,height=850))
            expect(public).to_have_attribute('src',cover)
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
            page.screenshot(path=str(Path(screenshots)/f'arclet-dev-listing-verified-{width}.png'),full_page=True)
    editor=page.locator('.listing-editor')
    def saved():
        return send('developer',dict(action='get',game=game),cookie=owner_cookie)['developer']

    initial=saved()
    edit_description=editor.get_by_role('button',name='Edit: Description')
    save_listing=editor.get_by_role('button',name='Save listing')
    submit_listing=page.get_by_role('button',name='Submit listing for review')
    edit_description.click()
    expect(save_listing).to_have_count(0)
    expect(submit_listing).to_have_count(0)
    body=editor.get_by_role('textbox',name='Description')
    body.fill('Tentative')
    expect(save_listing).to_be_enabled()
    body.fill('   ')
    expect(save_listing).to_have_count(0)
    body.fill('Discard me')
    editor.get_by_role('button',name='Cancel',exact=True).click()
    expect(body).to_have_count(0)
    expect(save_listing).to_have_count(0)
    edit_description.click()
    expect(body).to_have_value('')
    body.press('Escape')
    expect(body).to_have_count(0)
    page.reload()
    expect(page.locator('.listing-review-bar .release-chip')).to_have_text('No changes')
    current=saved()
    assert current['listing_revision']==initial['listing_revision']
    assert current['description_en']==initial['description_en']

    # Seed a private replacement, then discard it without touching other media.
    draft='f'*128+'.png'
    sql(f"""UPDATE developer_projects SET assets=assets||jsonb_build_object('cover','{draft}'),
             services_revision=services_revision+1 WHERE game='{game}'""")
    page.reload()
    expect(public).to_have_count(2)
    expect(public.first).to_have_attribute('src',cover)
    expect(public.last).to_have_attribute('src',f'/api/v1/developer/assets/{game}/{draft}')
    expect(submit_listing).to_be_enabled()
    page.get_by_role('button',name='Discard draft cover').click()
    expect(page.locator('.listing-review-bar .release-chip')).to_have_text('No changes')
    expect(submit_listing).to_have_count(0)
    expect(public).to_have_count(1)
    expect(public).to_have_attribute('src',cover)
    current=saved()
    assert current['assets']==initial['assets'] and not current['cover_removed']

    # An explicit removal is different. It must remain reversible after reload.
    page.once('dialog',lambda dialog:dialog.accept())
    page.get_by_role('button',name='Remove · Cover').click()
    expect(page.locator('.media-cover')).to_contain_text('Draft · cover removed')
    expect(submit_listing).to_be_enabled()
    assert saved()['listing_changes']==['cover']
    page.reload()
    page.get_by_role('button',name='Undo cover removal').click()
    expect(page.locator('.listing-review-bar .release-chip')).to_have_text('No changes')
    page.reload()
    expect(public).to_have_attribute('src',cover)
    expect(page.locator('.listing-review-bar .release-chip')).to_have_text('No changes')
    expect(submit_listing).to_have_count(0)
    current=saved()
    assert current['assets']==initial['assets'] and not current['cover_removed']
    editor.get_by_role('button',name='Edit: Game title').click()
    editor.get_by_role('textbox',name='Game title').fill('Orbital Garden Deluxe')
    expect(page.get_by_role('button',name='Submit listing for review')).to_have_count(0)
    editor.get_by_role('button',name='Save listing').click()
    expect(page.get_by_role('button',name='Submit listing for review')).to_be_enabled()
    assert saved()['listing_changes']==['title']
    page.goto(project+'?view=access')
    expect(page.get_by_role('button',name='Remove access')).to_be_visible()
    page.goto(project+'?view=analytics')
    expect(page.get_by_role('heading',name='Store analytics')).to_be_visible()
    page.goto(project+'?view=services')
    expect(page.locator('.services')).to_be_visible()

    login(tester_cookie)
    page.goto(project)
    expect(page.locator('.release-main-text')).to_have_text('v0.1.1')
    expect(page.get_by_role('link',name='Edit listing',exact=False)).to_have_count(0)
    expect(page.get_by_role('link',name='Upload build',exact=False)).to_have_count(0)
    page.goto(project+'?view=listing')
    expect(page.locator('.listing-editor')).to_have_count(0)
    page.get_by_role('link',name='Builds',exact=True).click()
    check_build_actions()
    page.locator('#build-'+future+' > summary').click()
    expect(page.get_by_role('link',name='Download')).to_be_visible()
    expect(page.get_by_role('button',name='Submit for review')).to_have_count(0)
    expect(page.locator('input[accept=".arc"]')).to_have_count(0)
    browser.close()

print('ok   owner/tester Overview, release lifecycle, submit/refresh, upload UI, SDK, original routes, desktop/mobile')
