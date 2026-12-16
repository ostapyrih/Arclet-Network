"""Developer Console navigation against a disposable migrated local server."""
import os
import secrets

from identity import PORT, send
from playwright.sync_api import expect, sync_playwright

game = 'nav-' + secrets.token_hex(4)
owner = send('register', dict(nick='Owner' + secrets.token_hex(4), password=secrets.token_hex(12)))
send('developer', dict(action='create', game=game, titleEN='Moon Garden'), cookie=owner['cookie'])
base = f'http://127.0.0.1:{PORT}'
project = f'{base}/developer/games/{game}/'
with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM', '/usr/bin/chromium'),
        args=['--no-sandbox', '--disable-gpu', '--no-zygote', '--single-process'])
    page = browser.new_page()
    page.set_default_timeout(6000)
    page.add_init_script("""
        localStorage.setItem('arclet-language','en')
        window.sawLogin=false
        new MutationObserver(records=>{
          if(document.querySelector('input[autocomplete="current-password"]'))window.sawLogin=true
        }).observe(document,{subtree:true,childList:true})
    """)
    name,value = owner['cookie'].split('=',1)
    page.context.add_cookies([dict(name=name,value=value,domain='127.0.0.1',path='/',secure=True)])
    page.route('https://ostapyrih.github.io/Arclet-Store/catalog.json',
        lambda route:route.fulfill(json={'games':[]},headers={'access-control-allow-origin':'*'}))
    sessions = []
    def check_session(route):
        sessions.append(route.request.url)
        route.continue_()
    page.route('**/api/v1/id/me',check_session)
    pending = []
    page.route('**/api/v1/id/me',lambda route:pending.append(route),times=1)
    page.goto(base+'/developer/',wait_until='domcontentloaded')
    expect(page.get_by_role('status')).to_have_text('Loading…')
    expect(page.locator('input[autocomplete="current-password"]')).to_have_count(0)
    pending.pop().fallback()
    page.get_by_role('link',name='Moon Garden').click()
    nav = page.get_by_role('navigation',name='Project sections')
    expect(nav).to_be_visible()
    page.evaluate("window.projectNav=document.querySelector('.release-tabs')")
    # Observe the handler's decision without actually opening a new tab or
    # visiting an external site. The document listener runs after React.
    assert page.evaluate('''() => {
        const nav=window.projectNav
        const original=nav.querySelector('a[href*="view=builds"]')
        const cases=[{metaKey:true},{ctrlKey:true},{shiftKey:true},{altKey:true},{button:1},
                     {attr:"target",value:"_blank"},{attr:"download",value:""},
                     {attr:"href",value:"https://example.org/developer/"},
                     {attr:"href",value:"/api/v1/developer/builds/example/hash"}]
        return cases.every(({attr,value,...options})=>{
          const link=original.cloneNode(true)
          if(attr)link.setAttribute(attr,value)
          nav.append(link)
          let native=false
          document.addEventListener("click",event=>{
            native=!event.defaultPrevented
            event.preventDefault()
          },{once:true})
          link.dispatchEvent(new MouseEvent("click",{bubbles:true,cancelable:true,...options}))
          link.remove()
          return native
        })
    }''')
    for width in (1280,360):
        page.set_viewport_size(dict(width=width,height=820))
        for label,view in [('Builds','builds'),('Store listing','listing'),('Testers','access'),
                           ('Analytics','analytics'),('Services','services'),('Overview','')]:
            tab = nav.get_by_role('link',name=label,exact=True)
            tab.click()
            expect(tab).to_have_attribute('aria-current','page')
            expect(page).to_have_url(project+('?view='+view if view else ''))
            assert page.evaluate("window.projectNav===document.querySelector('.release-tabs')")
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'),(label,width)
            assert nav.evaluate('''nav => {
                const style = getComputedStyle(nav)
                return style.paddingTop === style.paddingBottom &&
                       style.borderTopColor === style.borderBottomColor
            }'''), (label,width)
    page.go_back()
    expect(nav.get_by_role('link',name='Services')).to_have_attribute('aria-current','page')
    page.go_forward()
    expect(nav.get_by_role('link',name='Overview')).to_have_attribute('aria-current','page')
    page.get_by_role('link',name='Upload build').click()
    expect(page).to_have_url(project+'?view=builds#build-upload')
    expect(page.locator('#build-upload')).to_be_in_viewport()
    nav.get_by_role('link',name='Builds',exact=True).click()
    expect(page).to_have_url(project+'?view=builds')
    page.go_back()
    expect(page).to_have_url(project+'?view=builds#build-upload')
    assert len(sessions)==1 and not page.evaluate('window.sawLogin')
    page.reload()
    expect(page.locator('#build-upload')).to_be_in_viewport()
    assert len(sessions)==2 and not page.evaluate('window.sawLogin')
    page.get_by_role('link',name='All projects').click()
    page.get_by_role('link',name='CLI access').click()
    expect(page.get_by_role('heading',name='CLI sign-in')).to_be_visible()
    page.get_by_role('link',name='Projects',exact=False).first.click()
    expect(page.get_by_role('heading',name='Your projects')).to_be_visible()
    assert len(sessions)==2
    page.route('**/api/v1/id/me',lambda route:route.fulfill(status=503,json={}),times=1)
    page.reload()
    expect(page.get_by_role('alert')).to_contain_text('Could not check your session')
    assert not page.evaluate('window.sawLogin')
    page.get_by_role('button',name='Retry').click()
    expect(page.get_by_role('heading',name='Your projects')).to_be_visible()
    assert not page.evaluate('window.sawLogin')
    page.context.clear_cookies()
    page.goto(project+'?view=listing')
    expect(page.get_by_role('heading',name='Sign in to Arclet ID')).to_be_visible()
    browser.close()

print('ok   shared developer navigation, history, deep links, auth gate, retry and signed-out login')
