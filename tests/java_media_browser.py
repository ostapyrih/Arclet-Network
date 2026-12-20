"""Private import artwork and library flow in Chromium against fixture APIs."""
import base64
import io
import os
import struct
import zipfile
import zlib
from email import policy
from email.parser import BytesParser
from pathlib import Path
from urllib.parse import urlparse

from playwright.sync_api import expect, sync_playwright

root = Path(__file__).resolve().parents[1]
base = 'http://127.0.0.1:8787'
game = 'java-11223344aabbccdd'
mode = {'owner':True,'have_cover':True,'have_icon':True}
cover_requests, imports, external, errors = [], [], [], []


def rgba_png(pixels, width=16, height=16):
    def chunk(name, body):
        return struct.pack('>I',len(body))+name+body+struct.pack('>I',zlib.crc32(name+body))
    rows = (b'\0'+bytes(pixels[(y*width*4):((y+1)*width*4)]) for y in range(len(pixels)//(width*4)))
    return b'\x89PNG\r\n\x1a\n'+chunk(b'IHDR',struct.pack('>IIBBBBB',width,height,8,6,0,0,0))+chunk(
        b'IDAT',zlib.compress(b''.join(rows)))+chunk(b'IEND',b'')


red=rgba_png([255,0,0,255]*256)
blue=rgba_png([0,0,255,255]*256)
blue_partial=rgba_png(([0,0,255,255]*8+[0,0,0,0]*8)*16)
green=rgba_png([0,255,0,255]*256)
oversize=rgba_png([],width=5000,height=5000)
fallback_manifest='MIDlet-Name: Mini Racer\r\nMIDlet-1: Racer, /broken.png, Main\r\nMIDlet-Icon: /suite.png\r\n\r\n'
manifest='MIDlet-Name: Mini Racer\r\nMIDlet-1: Racer, /Art/\r\n icon.png, Main\r\nMIDlet-2: Other, /second.png, Second\r\nMIDlet-Icon: /suite.png\r\n\r\n'
invalid_manifest='MIDlet-Name: No icon\r\nMIDlet-1: Launcher, https://example.invalid/icon.png, Main\r\nMIDlet-2: Other, /second.png, Second\r\n\r\n'
package=b'J2PK'+bytes(28)+b'Packaged Racer'+bytes(50)


def archive(content):
    result=io.BytesIO()
    with zipfile.ZipFile(result,'w',compression=zipfile.ZIP_DEFLATED) as z:
        z.writestr('META-INF/MANIFEST.MF',content)
        z.writestr('Art/icon.png',blue_partial)
        z.writestr('second.png',red)
        z.writestr('broken.png',oversize)
        z.writestr('suite.png',green)
    return result.getvalue()


def route(r):
    url=r.request.url
    path=urlparse(url).path
    if not url.startswith(base+'/'):
        external.append(url)
        return r.abort()
    if path=='/id/':
        return r.fulfill(path=root/'web/index.html')
    if path in ('/id/app.js','/id/app.css'):
        return r.fulfill(path=root/'web/dist'/path.rsplit('/',1)[1])
    if path=='/id/java/prepare.js':
        return r.fulfill(content_type='application/javascript',
                         body="export async function prepareJar(){return new Blob(['fixture J2P']);}")
    if path=='/api/v1/id/me':
        return r.fulfill(json={'nick':'Importer'})
    if path=='/api/v1/id/devices':
        return r.fulfill(json={'devices':[dict(number=3,name='Dev Console',owner=mode['owner'],
          online=True,firmware='0.1.40',free=2048,games={game:1},titles={game:'Mini Racer'},queue=[],
          # Deliberately return the media for a guest too; the UI must not read or render it.
          java_media={game:{'cover':True,'icon':base64.b64encode(bytes([3])*256).decode() if mode['have_icon'] else None}})]})
    if path=='/api/v1/id/java-cover':
        assert mode['owner'] and r.request.method=='GET'
        cover_requests.append(url)
        return r.fulfill(status=200 if mode['have_cover'] else 404,content_type='image/png',body=green if mode['have_cover'] else b'')
    if path=='/api/v1/id/import':
        assert url.endswith('?console=3')
        content_type=r.request.headers['content-type']
        body=r.request.post_data_buffer
        if content_type.startswith('multipart/form-data;'):
            parsed = BytesParser(policy=policy.default).parsebytes(
                f'Content-Type: {content_type}\r\n\r\n'.encode() + body)
            parts={part.get_param('name',header='content-disposition'):part.get_payload(decode=True) for part in parsed.iter_parts()}
            assert mode['owner']
            imports.append(parts)
        else:
            imports.append(body)
        return r.fulfill(json={})
    return r.fulfill(status=404,body='')


with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),
        args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page=browser.new_page(viewport=dict(width=1280,height=1000),has_touch=True,is_mobile=True)
    page.set_default_timeout(6000)
    page.on('pageerror',lambda error:errors.append(str(error)))
    page.route('**/*',route)
    page.goto(base+'/id/')
    expect(page.locator('.private-java-game .gameIcon .game-icon')).to_be_visible()
    expect(page.locator('.private-java-game img, .private-java-game .java-artwork')).to_have_count(0)
    page.locator('.tools').click()
    form=page.locator('.game-upload')
    file_picker=form.locator('input[type=file]').first
    expect(form.get_by_role('heading',name='Import Game')).to_be_visible()
    file_picker.set_input_files(dict(name='Racer.jar',mimeType='application/java-archive',buffer=b'not a game'))
    expect(form.get_by_role('alert')).to_contain_text('Unsupported game format')
    expect(form.get_by_role('button',name='Add game')).to_be_disabled()
    file_picker.set_input_files(dict(name='Archive.jar',mimeType='application/java-archive',buffer=archive('Manifest-Version: 1.0\r\n\r\n')))
    expect(form.get_by_role('alert')).to_contain_text('Unsupported game format')
    assert not imports
    file_picker.set_input_files(dict(name='Racer.bin',mimeType='application/octet-stream',buffer=archive(manifest)))
    media=form.locator('.java-import-media')
    expect(media.get_by_text('From the game manifest.')).to_be_visible()
    expect(media.locator('.java-artwork strong')).to_have_text('Mini Racer')
    expect(media.locator('.java-art-tile.mono svg')).to_have_count(1)
    expect(media.locator('.java-icon-previews .game-icon path[fill="rgb(0 0 192)"]')).to_have_count(1)
    form.locator('input[type=file]').nth(1).set_input_files(dict(name='custom.png',mimeType='image/png',buffer=red))
    expect(media.get_by_text('Using your image.')).to_be_visible()
    expect(media.locator('.java-icon-previews .game-icon path[fill="rgb(224 0 0)"]')).to_have_count(1)
    media.get_by_role('button',name='Use manifest icon').click()
    expect(media.locator('.java-icon-previews .game-icon path[fill="rgb(0 0 192)"]')).to_have_count(1)
    form.locator('input[type=file]').nth(2).set_input_files(dict(name='gameplay.png',mimeType='image/png',buffer=red))
    expect(media.locator('.java-artwork canvas')).to_be_visible()
    assert media.locator('canvas').evaluate('(node)=>node.width<=512&&node.height<=512')
    for locale in ('en','uk'):
        page.evaluate("locale=>localStorage.setItem('arclet-language',locale)",locale)
        page.reload()
        page.locator('.tools').click()
        file_picker.set_input_files(dict(name='Racer.jar',mimeType='application/java-archive',buffer=archive(manifest)))
        expect(media.locator('.java-icon-previews .game-icon')).to_have_count(1)
        form.locator('input[type=file]').nth(2).set_input_files(dict(name='gameplay.png',mimeType='image/png',buffer=red))
        expect(media.locator('canvas')).to_be_visible()
        for width in (320,390,1280):
            page.set_viewport_size(dict(width=width,height=1000))
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'),(locale,width)
            if locale=='uk' and width==390 and os.getenv('JAVA_MEDIA_SCREENSHOTS'):
                page.screenshot(path='/tmp/arclet-java-media-built-390.png',full_page=True)

    page.evaluate("localStorage.setItem('arclet-language','en')")
    page.reload()
    page.locator('.tools').click()
    file_picker.set_input_files(dict(name='Racer.jar',mimeType='application/java-archive',buffer=archive(manifest)))
    expect(media.get_by_text('From the game manifest.')).to_be_visible()
    form.locator('input[type=file]').nth(2).set_input_files(dict(name='gameplay.png',mimeType='image/png',buffer=red))
    expect(media.locator('canvas')).to_be_visible()
    page.get_by_role('button',name='Add game',exact=True).click()
    expect(form.get_by_role('status')).to_contain_text('Queued.')
    expected=bytes([3]*8+[0]*8)*16
    assert imports[-1]['package']==b'fixture J2P' and imports[-1]['icon']==expected
    assert imports[-1]['cover'].startswith(b'\xff\xd8') and len(imports[-1]['cover'])<=256*1024

    file_picker.set_input_files(dict(name='Fallback.jar',mimeType='application/java-archive',buffer=archive(fallback_manifest)))
    expect(media.locator('.java-icon-previews .game-icon path[fill="rgb(0 224 0)"]')).to_have_count(1)
    file_picker.set_input_files(dict(name='NoIcon.jar',mimeType='application/java-archive',buffer=archive(invalid_manifest)))
    expect(media.get_by_text('No icon in use.',exact=False)).to_be_visible()
    expect(media.locator('.java-icon-previews .game-icon')).to_have_count(0)
    form.locator('input[type=file]').nth(1).set_input_files(dict(name='oversized.png',mimeType='image/png',buffer=oversize))
    expect(media.get_by_role('alert')).to_contain_text('Choose a valid PNG or JPEG')
    page.get_by_role('button',name='Add game',exact=True).click()
    expect(form.get_by_role('status')).to_contain_text('Queued.')
    assert imports[-1]==b'fixture J2P'

    file_picker.set_input_files(dict(name='from-package.jar',mimeType='application/octet-stream',buffer=package))
    expect(media.locator('.java-artwork strong')).to_have_text('Packaged Racer')
    page.get_by_role('button',name='Add game',exact=True).click()
    expect(form.get_by_role('status')).to_contain_text('Queued.')
    assert imports[-1]==package

    mode.update(have_cover=False)
    page.reload()
    expect(page.locator('.private-java-game .gameIcon .game-icon')).to_have_count(1)
    mode.update(have_icon=False,have_cover=True)
    page.reload()
    expect(page.locator('.private-java-game .gameIcon')).to_have_text('MR')
    expect(page.locator('.private-java-game .game-icon, .private-java-game img')).to_have_count(0)
    mode.update(have_icon=True)  # Visitor must not render deliberately included private icon.
    assert not cover_requests
    mode.update(owner=False)
    page.reload()
    expect(page.locator('.library .gameIcon')).to_have_text('MR')
    expect(page.locator('.library .game img, .library .game-icon')).to_have_count(0)
    page.locator('.tools').click()
    file_picker.set_input_files(dict(name='Private.jar',mimeType='application/java-archive',buffer=archive(manifest)))
    expect(media).to_have_count(0)
    page.get_by_role('button',name='Request installation',exact=True).click()
    expect(form.get_by_role('status')).to_contain_text('Request sent')
    assert imports[-1]==b'fixture J2P' and not cover_requests
    assert not external and not errors,(external,errors)
    browser.close()
    print('ok  Java ME: declared MIDlet-1 icon, suite fallback, bounded media, JPEG cover/RGB332 upload, private library icon and placeholder, raw/guest, EN/UK mobile & desktop')
