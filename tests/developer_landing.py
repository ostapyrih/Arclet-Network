"""Projects landing browser regression. npm run build in web/ first."""
import base64
import os
from pathlib import Path

from catalog_browser_fixture import base as store_base, v1_documents
from playwright.sync_api import expect, sync_playwright

web = Path(__file__).resolve().parents[1] / 'web'
base = 'http://127.0.0.1:8787'
icon = base64.b64encode(bytes([225, 47, 28, 255] * 64)).decode()
projects = [
    dict(game='ardubreakout', title='ArduBreakout', owned=True, review_kind='build', review_status='review'),
    dict(game='arduventure', title='Arduventure', owned=False),
    dict(game='microcity', title='MicroCity', owned=True, review_kind='listing', review_status='approved'),
    dict(game='tinydungeon', title='Tiny Dungeon', owned=True),
]
catalog = [
    dict(id='ardubreakout', version='0.1.1', icon_base64=icon),
    dict(id='arduventure', version='1.0.2', icon_base64=icon),
    dict(id='microcity', version='1.1.0', icon_base64=icon),
]
files = v1_documents(dict(games=catalog))
with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM', '/usr/bin/chromium'),
        ignore_default_args=['--hide-scrollbars'],args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page = browser.new_page(viewport=dict(width=1120,height=740),is_mobile=True,has_touch=True)
    page.set_default_timeout(5000)
    page.add_init_script("if (!localStorage.getItem('arclet-language'))localStorage.setItem('arclet-language','en')")
    mode = {'projects':projects,'reviewer':True,'catalog':True}
    reads = []
    def route(r):
        url = r.request.url
        if url.startswith(base+'/developer/'):
            r.fulfill(path=web/'index.html')
        elif url in (base+'/id/app.js',base+'/id/app.css'):
            r.fulfill(path=web/'dist'/url.split('/')[-1])
        elif url==base+'/api/v1/id/me':
            r.fulfill(json={'nick':'Example'})
        elif url==base+'/api/v1/id/store-analytics':
            r.fulfill(json={'storeAnalytics':[]})
        elif url==base+'/api/v1/id/developer':
            req=r.request.post_data_json
            action=req['action']
            reads.append(action)
            if action=='get':
                p=next(x for x in mode['projects'] if x['game']==req['game'])
                r.fulfill(json=dict(developer=dict(p,assets={},builds=[],submissions=[],testers=[],listing_review_allowed=False,listing_has_changes=False)))
            elif action=='create':
                mode['projects']=[*mode['projects'],dict(game=req['game'],title=req['titleEN'],owned=True)]
                r.fulfill(json={})
            else:
                r.fulfill(json=dict(reviewer=mode['reviewer'],developer=mode['projects'] if action=='list' else []))
        elif url.startswith(store_base):
            path=url.removeprefix(store_base)
            assert path in files and '/games/' not in path, path
            reads.append('catalog-index' if path=='v1/index.json' else 'catalog-page')
            r.fulfill(status=200 if mode['catalog'] else 503,json=files[path],
                headers={'access-control-allow-origin':'*'})
        else:
            r.fulfill(status=404,body='')
    page.route('**/*',route)
    page.goto(base+'/developer/')
    expect(page.get_by_text('v0.1.1')).to_be_visible()
    expect(page.get_by_text('Build in review')).to_be_visible()
    expect(page.get_by_text('Listing approved')).to_be_visible()
    expect(page.get_by_text('In Store',exact=True)).to_be_visible()
    expect(page.get_by_text('Not in Store',exact=True)).to_be_visible()
    expect(page.locator('.projects-icon svg')).to_have_count(3)
    assert reads==['list','catalog-index','catalog-page'],reads
    toolbar=page.get_by_role('navigation',name='Developer Console')
    def tab_style(nav):
        return nav.evaluate('''nav => {
          const s=getComputedStyle(nav), a=getComputedStyle(nav.querySelector('a[aria-current="page"]'))
          return [s.paddingTop,s.paddingBottom,s.borderTopColor,s.borderBottomColor,s.backgroundColor,a.backgroundColor]
        }''')
    style=tab_style(toolbar)
    assert style[0]==style[1]=='4px' and style[2]==style[3]
    for target,label in [('analytics/','Analytics'),('review/','Review queue')]:
        expect(page.get_by_role('link',name=label)).to_have_attribute('href','/developer/'+target)
    search=page.get_by_role('searchbox')
    search.fill('CITY')
    expect(page.locator('.projects-table tbody tr')).to_have_count(1)
    expect(page.locator('output')).to_have_text('Projects: 1')
    search.fill('not-here')
    expect(page.get_by_text('No matching projects.')).to_be_visible()
    search.fill('')
    expect(page.locator('.projects-table tbody tr')).to_have_count(4)
    if os.getenv('ARCLET_PROJECTS_SCREENSHOTS'):
        page.screenshot(path='/tmp/arclet-projects-landing-desktop.png',full_page=True)
    page.get_by_role('link',name='ArduBreakout',exact=True).click()
    expect(page.get_by_role('link',name='Store listing')).to_be_visible()
    assert style==tab_style(page.get_by_role('navigation',name='Project sections'))
    page.go_back()
    expect(page.get_by_role('heading',name='Your projects')).to_be_visible()
    page.get_by_role('link',name='New project').click()
    page.get_by_label('English title').fill('Orbit')
    page.get_by_label('Game ID').fill('orbit')
    page.get_by_role('button',name='Create project').click()
    expect(page).to_have_url(base+'/developer/games/orbit/')
    assert 'create' in reads
    page.evaluate("localStorage.setItem('arclet-language','uk')")
    page.set_viewport_size(dict(width=360,height=800))
    page.goto(base+'/developer/')
    expect(page.get_by_role('heading',name='Ваші проєкти')).to_be_visible()
    expect(page.get_by_text('Збірка на перевірці')).to_be_visible()
    mobile_nav=page.get_by_role('navigation',name='Кабінет розробника')
    assert tab_style(mobile_nav)==style
    def tabs_fit(nav,count):
        expect(nav.get_by_role('link')).to_have_count(count)
        assert nav.evaluate("""nav => {
          const box=nav.getBoundingClientRect()
          return nav.scrollWidth<=nav.clientWidth+1 && nav.scrollLeft===0 &&
            [...nav.querySelectorAll('a')].every(a=>{
              const r=a.getBoundingClientRect()
              return r.height>=44 && a.scrollWidth<=a.clientWidth+1 &&
                     r.left>=box.left && r.right<=box.right && r.bottom<=box.bottom
            })
        }""")
    def project_icons_fit(width):
        slot, badge, radius, gap = (24,21,5,5) if width<=340 else (28,24,6,7) if width<=730 else (42,34,8,9)
        expect(page.locator('.projects-icon .game-icon')).to_have_count(3)
        return page.locator('.projects-name').evaluate_all("""(rows, [slot, badge, radius, gap]) => rows.every(row=>{
          const icon=row.querySelector('.projects-icon'), svg=icon.querySelector('.game-icon')
          const box=icon.getBoundingClientRect(), title=row.querySelector('.projects-title-link').getBoundingClientRect()
          if(box.width!==slot || box.height!==slot || Math.abs(title.left-box.right-gap)>.1)return false
          const frame=getComputedStyle(icon,'::before')
          const padding=(slot-2-badge)/2
          if(frame.content==='none' || frame.width!==badge+'px' || frame.height!==badge+'px' ||
             frame.borderRadius!==radius+'px' || frame.borderTopColor!=='rgb(51, 69, 78)' ||
             ![frame.marginLeft,frame.marginRight,frame.marginTop,frame.marginBottom].every(m=>parseFloat(m)===padding))return false
          if(!svg)return frame.backgroundColor==='rgb(27, 41, 47)' && icon.textContent.trim().length===2
          const r=svg.getBoundingClientRect(), style=getComputedStyle(svg)
          return r.width===badge && r.height===badge && style.borderRadius===radius+'px' && style.overflow==='hidden' && svg.getAttribute('shape-rendering')==='crispEdges' &&
            Math.abs(r.x+(r.width-box.width)/2-box.x)<.1 && Math.abs(r.y+(r.height-box.height)/2-box.y)<.1
        })""",[slot,badge,radius,gap])

    def project_controls_fit():
        return page.locator('.projects-table tbody').evaluate("""table => [...table.querySelectorAll('tr')].every(row=>{
          const rect=(sel)=>row.querySelector(sel).getBoundingClientRect()
          const cx=r=>(r.left+r.right)/2, cy=r=>(r.top+r.bottom)/2
          const tap=rect('.projects-open a'),box=rect('.projects-open-glyph'),arrow=rect('.projects-open-glyph svg')
          const badge=rect('.projects-status .release-chip'), title=rect('td:first-child'), version=rect('.projects-version')
          return tap.width>=44 && tap.height>=44 && box.width===32 && box.height===32 &&
            Math.abs(cx(box)-cx(arrow))<=.5 && Math.abs(cy(box)-cy(arrow))<=.5 &&
            Math.abs(cx(tap)-cx(box))<=.5 && Math.abs(cy(tap)-cy(row.getBoundingClientRect()))<=1 &&
            badge.left>=title.right && badge.right<=tap.left && badge.bottom<=version.top+1
        })""")
    tabs_fit(mobile_nav,3)
    assert project_controls_fit()
    page.get_by_role('link',name='Відкрити ArduBreakout',exact=True).click()
    expect(page).to_have_url(base+'/developer/games/ardubreakout/')
    page.go_back()
    expect(page.get_by_role('heading',name='Ваші проєкти')).to_be_visible()
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'), page.evaluate("""[...document.querySelectorAll("body *")].filter(e=>e.getBoundingClientRect().right>innerWidth).map(e=>[e.className,e.getBoundingClientRect().right])""")
    if os.getenv('ARCLET_PROJECTS_SCREENSHOTS'):
        for width in (320,360):
            page.mouse.move(0,0)
            page.evaluate("document.activeElement?.blur()")
            page.set_viewport_size(dict(width=width,height=920))
            page.screenshot(path=f'/tmp/arclet-mobile-project-controls-{width}.png',full_page=False)
    mode['projects'].append(dict(game='long-title', title='Довга назва гри зі статусом на перевірці', owned=True,
                                review_kind='listing',review_status='review'))
    for locale,toolbar_label,project_label,last in (
        ('en','Developer Console','Project sections','Services'),
        ('uk','Кабінет розробника','Розділи проєкту','Сервіси'),
    ):
        page.evaluate("locale=>localStorage.setItem('arclet-language',locale)",locale)
        for width in (1120,320,360,390,430):
            page.set_viewport_size(dict(width=width,height=820))
            page.goto(base+'/developer/',wait_until='domcontentloaded')
            toolbar=page.get_by_role('navigation',name=toolbar_label)
            expect(toolbar).to_be_visible()
            assert project_icons_fit(width),(locale,width,'project icon size and centering')
            if os.getenv('ARCLET_PROJECTS_ICON_SCREENSHOTS') and width in (320,390,1120):
                page.locator('.projects-table').screenshot(
                    path=Path(os.environ['ARCLET_PROJECTS_ICON_SCREENSHOTS'])/f'project-icon-{locale}-{width}.png')
            if width>730:
                continue
            tabs_fit(toolbar,3)
            assert project_controls_fit(),(locale,width)
            expect(page.locator('.projects-version').first).to_contain_text('v0.1.1')
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'),(locale,width,'landing')
            assert page.evaluate('''() => {
              const w=document.documentElement.clientWidth
              return [...document.querySelectorAll('.arc-header,.projects-heading,.projects-list')].every(el=>{
                const r=el.getBoundingClientRect()
                return Math.abs(w-r.right-r.left)<=1
              })
            }'''),(locale,width,'side gutters')
            page.goto(base+'/developer/games/ardubreakout/?view=services',wait_until='domcontentloaded')
            nav=page.get_by_role('navigation',name=project_label)
            expect(nav.get_by_role('link',name=last)).to_have_attribute('aria-current','page')
            tabs_fit(nav,6)
            nav.get_by_role('link').first.focus()
            for _ in range(5):page.keyboard.press('Tab')
            expect(nav.get_by_role('link',name=last)).to_be_focused()
            page.keyboard.press('Shift+Tab')
            focused=nav.get_by_role('link').nth(4)
            expect(focused).to_be_focused()
            page.keyboard.press('Enter')
            expect(focused).to_have_attribute('aria-current','page')
            page.go_back()
            expect(nav.get_by_role('link',name=last)).to_have_attribute('aria-current','page')
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'),(locale,width,'project',page.evaluate("""[...document.querySelectorAll('body *')].filter(e=>e.getBoundingClientRect().right>innerWidth).map(e=>[e.className,e.getBoundingClientRect().right])"""))
    page.set_viewport_size(dict(width=360,height=800))
    mode.update(projects=[projects[1]],reviewer=False,catalog=False)
    page.goto(base+'/developer/')
    expect(page.get_by_role('link',name='Черга перевірки')).to_have_count(0)
    expect(page.get_by_text('Магазин недоступний')).to_be_visible()
    expect(page.get_by_text('arduventure · Тестувальник')).to_be_visible()
    mode['projects']=[]
    page.reload()
    expect(page.get_by_role('heading',name='Проєктів ще немає')).to_be_visible()
    browser.close()

print('ok   projects landing, responsive UI, catalog/error, owner/tester labels, routes, search, creation')
