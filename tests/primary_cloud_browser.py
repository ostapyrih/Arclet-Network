"""Real primary-realm owner controls using only the isolated TLS/SQL fixture."""
import os
import re
import sys
from pathlib import Path
from playwright.sync_api import expect, sync_playwright
from catalog_browser_fixture import use_v1_catalog

base,game=sys.argv[1:]
assert re.fullmatch(r"https://127\.0\.0\.1:[0-9]+",base) and re.fullmatch("[a-z0-9_-]+",game)
owner=sys.stdin.read()
assert re.fullmatch(r"[a-f0-9]{64}",owner)
with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv("CHROMIUM","/usr/bin/chromium"),args=['--no-sandbox'])
    ctx=browser.new_context(ignore_https_errors=True)
    ctx.add_cookies([dict(name='__Host-arclet',value=owner,url=base+'/',httpOnly=True,secure=True,sameSite='Strict')])
    p=ctx.new_page()
    p.set_default_timeout(6500)
    p.route('**/*',lambda route:route.continue_() if route.request.url.startswith(base+'/') else route.abort())
    use_v1_catalog(p)
    errors=[]
    p.on('pageerror',lambda e: errors.append(str(e)))
    url=base+'/developer/games/'+game+'/?view=services#cloud-data'
    p.goto(url)
    root=p.locator('.cd-root')
    expect(root.locator('.cd-collection').first).to_contain_text('8 / 64 documents')
    expect(root.get_by_role('button',name='Testers',exact=True)).to_have_attribute('aria-pressed','true')
    root.get_by_role('button',name='Development',exact=True).click()
    expect(root.locator('.cd-collection')).to_contain_text('0 / 64 documents')
    expect(root.get_by_role('switch', name="Database access for Development")).to_be_checked()
    root.get_by_role('button',name='Testers',exact=True).click()
    expect(root.locator('.cd-collection').first).to_contain_text('8 / 64 documents')
    field=root.get_by_label("New private collection")
    field.fill('browser-loadout')
    root.get_by_role('button',name='Create',exact=True).click()
    expect(root.locator('.cd-collection').first).to_contain_text('browser-loadout')
    editor=root.locator('.cd-rules').first
    editor.locator('summary').click()
    editor.get_by_role('textbox').fill('{"version":1,"read":"signedIn","create":"isServer"}')
    editor.get_by_role('checkbox').check()
    editor.get_by_role('button',name='Validate',exact=True).click()
    expect(root.get_by_role('status').filter(has_text='No changes were saved')).to_be_visible()
    editor.get_by_role('button',name='Apply to Testers',exact=True).click()
    expect(root.get_by_role('status').filter(has_text='Rules applied')).to_be_visible()
    editor.locator('summary').click()
    expect(editor.get_by_role('checkbox')).to_be_checked()
    expect(editor.get_by_role('textbox')).to_have_value(re.compile('isServer'))
    field.fill('inventory')
    root.get_by_role('button',name='Create',exact=True).click()
    expect(root.get_by_role('alert')).to_contain_text('already exists')
    root.get_by_role('button',name='Store',exact=True).click()
    expect(root.locator('.cd-collection')).to_have_count(1)
    expect(root.locator('.cd-collection')).to_contain_text('0 / 64 documents')
    switch=root.get_by_role('switch', name="Database access for Store")
    expect(switch).to_be_checked()
    switch.click()
    expect(switch).not_to_be_checked()
    expect(root.get_by_role('status')).to_contain_text('Existing data was kept')
    switch.click()
    expect(switch).to_be_checked()
    for locale in ('en','uk'):
        p.evaluate("lang=>localStorage.setItem('arclet-language',lang)",locale)
        p.reload()
        expect(root.locator('.cd-collection')).to_have_count(3)
        for width in (320,390,1280):
            p.set_viewport_size(dict(width=width,height=920))
            assert p.evaluate("document.documentElement.scrollWidth <= innerWidth"),(width,locale)
            if os.getenv('ARCLET_SCREENSHOTS'):
                p.locator('.services').screenshot(path=Path(os.environ['ARCLET_SCREENSHOTS'])/f'cloud-data-primary-{locale}-{width}.png')

    p.evaluate("localStorage.setItem('arclet-language','en')")
    p.set_viewport_size(dict(width=1280,height=920))
    p.reload()
    p.get_by_role('link',name='Cloud Storage',exact=True).click()
    expect(root.get_by_role('heading',name='Cloud Storage')).to_be_visible()
    expect(root.get_by_role('combobox',name='Environment',exact=True)).to_have_value('testers')
    expect(root.locator('.cd-filemetrics')).to_have_count(0)
    root.get_by_role('button',name='New',exact=True).click()
    root.get_by_label('Collection name').fill('browser-files')
    root.get_by_role('button',name='Apply to Testers').click()
    expect(root.get_by_role('heading',name='browser-files')).to_be_visible()
    root.get_by_role('button',name='Upload',exact=True).click()
    modal=p.get_by_role('dialog',name='Manage file')
    modal.locator('input[type=file]').set_input_files(
        dict(name='field-notes.txt',mimeType='text/plain',buffer=b'initial notes'))
    expect(modal.get_by_label('File key')).to_have_value('field-notes')
    modal.get_by_role('button',name='Save',exact=True).click()
    row=root.locator('.cd-file-entry').filter(has_text='field-notes')
    expect(row).to_contain_text('text/plain')
    row.get_by_role('button',name='Edit',exact=True).click()
    modal.get_by_label('Text contents').fill('changed notes')
    modal.get_by_role('button',name='Save',exact=True).click()
    expect(modal).not_to_be_visible()
    with p.expect_download() as save:
        row.get_by_role('button',name='Download',exact=True).click()
    assert save.value.suggested_filename=='field-notes.txt' and Path(save.value.path()).read_text()=='changed notes'
    root.get_by_role('combobox',name='Environment',exact=True).select_option('production')
    expect(root.locator('.cd-file-entry')).to_have_count(0)
    root.get_by_role('combobox',name='Environment',exact=True).select_option('testers')
    expect(row).to_have_count(1)
    root.get_by_role('button',name='Rules',exact=True).click()
    expect(root.get_by_label('Rules JSON',exact=False)).to_be_visible()
    root.get_by_role('button',name='Files',exact=True).click()
    for width in (320,390,1280):
        p.set_viewport_size(dict(width=width,height=920))
        assert p.evaluate("document.documentElement.scrollWidth <= innerWidth"),width
        if os.getenv('ARCLET_SCREENSHOTS'):
            p.locator('.services').screenshot(path=Path(os.environ['ARCLET_SCREENSHOTS'])/f'cloud-storage-{width}.png')
    row.get_by_role('button',name='Delete',exact=True).click()
    modal.get_by_role('button',name='Cancel',exact=True).click()
    expect(row).to_have_count(1)
    row.get_by_role('button',name='Delete',exact=True).click()
    modal.get_by_role('button',name='Delete file',exact=True).click()
    expect(row).to_have_count(0)
    assert not errors,errors
    browser.close()
    print('Real primary owner UI: Development/Testers/Store separation, create/conflict, quota meters, toggle, English/Ukrainian 320/390/1280 and live local Console Storage upload/edit/download/delete passed.')
