"""Desktop/mobile Chromium using the built /id/ SPA and a live local fixture server."""
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import threading
from urllib.parse import urlparse

from playwright.sync_api import expect, sync_playwright


WEB = Path(__file__).resolve().parents[1] / 'web'
MiB, GiB = 1 << 20, 1 << 30
OWNER = dict(number=9, name='Kodeck', owner=True, online=True, firmware='0.2.8', free=901*1024,
             games={}, queue=[], canPlace=True, canChangeGameStorage=True,
             gameStorage=dict(policy='sd', revision=71, pending=dict(policy='ask', revision=72)),
             storageSeen='2026-01-02T03:04:05Z')
INTERNAL = dict(state='mounted', free=1024**2, total=4*MiB)
ASSETS = {
    '/id/': (WEB/'index.html','text/html'),
    '/id/app.js':(WEB/'dist/app.js','text/javascript'),
    '/id/app.css':(WEB/'dist/app.css','text/css'),
}


@contextmanager
def local_site():
    report = dict(OWNER)
    requests = []

    class Pages(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def respond(self, status, data, content):
            self.send_response(status)
            self.send_header('Content-Type',content)
            self.send_header('Content-Length',str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def do_GET(self):
            path = urlparse(self.path).path
            if path in ASSETS:
                file, content = ASSETS[path]
                return self.respond(200,file.read_bytes(),content)
            return self.respond(404,b'', 'text/plain')

        def do_POST(self):
            self.rfile.read(int(self.headers.get('Content-Length','0')))
            requests.append(self.path)
            reply = {'nick':'fixture'} if self.path=='/api/v1/id/me' else {'devices':[report]} if self.path=='/api/v1/id/devices' else {}
            return self.respond(200,json.dumps(reply).encode(),'application/json')

    server = ThreadingHTTPServer(('127.0.0.1',0),Pages)
    worker = threading.Thread(target=server.serve_forever,daemon=True)
    worker.start()
    try:
        yield f'http://127.0.0.1:{server.server_port}/id/',report,requests
    finally:
        server.shutdown()
        worker.join()
        server.server_close()


with sync_playwright() as pw, local_site() as (url,report,requests):
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),
                                 args=['--no-sandbox','--disable-gpu','--no-zygote','--single-process'])
    page = browser.new_page(viewport=dict(width=1240,height=920))
    page.set_default_timeout(10000)
    errors = []
    page.on('pageerror',lambda error: errors.append(str(error)))
    stats = page.locator('.hero .stats')
    labels, values = stats.locator('small'), stats.locator('strong')
    record_time = page.locator('.hero time')
    report['storage'] = dict(internal=INTERNAL,sd=dict(state='mounted',free=6*GiB,total=8*GiB))

    def preview(label):
        if directory := os.getenv('SNAPSHOTS'):
            page.locator('.hero').screenshot(path=Path(directory)/f'console-storage-{label}.png')

    def check_grid(width,expected_columns):
        page.set_viewport_size(dict(width=width,height=920))
        assert stats.evaluate("s=>getComputedStyle(s).gridTemplateColumns.split(' ').length") == expected_columns, width
        assert stats.evaluate("s=>[...s.children].every(c=>c.scrollWidth<=c.clientWidth)"), width
        assert page.evaluate('document.documentElement.scrollWidth <= window.innerWidth'), width

    page.goto(url)
    expect(labels).to_have_text(['Firmware','Free space','Installed games','SD Card'])
    expect(values).to_have_text(['0.2.8','1024 KiB','0','6 / 8 GiB free'])
    expect(values.nth(1)).to_have_attribute('title','1 MiB free of 4 MiB')
    expect(values.nth(3)).to_have_attribute('title','6 GiB free of 8 GiB')
    expect(record_time).to_have_count(0)
    expect(page.get_by_text('Last reported',exact=False)).to_have_count(0)
    check_grid(1240,4)
    preview('desktop')
    check_grid(390,2)
    preview('mobile-en')
    page.evaluate("localStorage.setItem('arclet-language','uk')")
    page.reload()
    expect(labels).to_have_text(['Прошивка','Вільне місце','Встановлено ігор','SD-карта'])
    expect(values).to_have_text(['0.2.8','1024 КіБ','0','6 / 8 ГіБ вільно'])
    check_grid(390,2)
    preview('mobile-uk')
    for width in [320,360,375,390,730,731,850,1240]:
        check_grid(width,2 if width<=730 else 4)
    settings=page.locator('.console-preferences')
    importing=page.locator('.console-import')
    expect(settings.locator('.storage-setting')).to_be_hidden()
    expect(importing.locator('.storage-setting')).to_have_count(0)
    importing.locator('summary').click()
    expect(importing.get_by_role('heading',name='Імпортувати гру')).to_be_visible()
    expect(importing.locator('.storage-setting')).to_have_count(0)
    expect(settings.locator('.storage-setting')).to_be_hidden()
    importing.locator('summary').click()
    settings.locator('summary').press('Enter')
    expect(settings.get_by_role('heading',name='Типове сховище ігор')).to_be_visible()
    expect(settings.get_by_text('Очікуємо, поки консоль застосує:',exact=False)).to_be_visible()
    expect(importing.locator('form')).to_be_hidden()
    expect(importing.locator('.storage-setting')).to_have_count(0)
    assert all(not path.endswith('/storage-preference') for path in requests), requests

    for internal,sd,expected_internal,expected_sd in [
        (INTERNAL,dict(state='unavailable'),'1024 КіБ','Недоступно'),
        (dict(state='unknown'),dict(state='unknown'),'Невідомо','Невідомо'),
        (INTERNAL,dict(state='needs_format'),'1024 КіБ','Не відформатовано'),
        (dict(state='mounted',free=0,total=4*MiB),dict(state='mounted',free=0,total=8*GiB),
         '0 КіБ','0 Б / 8 ГіБ вільно'),
        (dict(state='mounted',free=9,total=8),dict(state='mounted',free=-1,total=8),'Невідомо','Невідомо'),
    ]:
        report['storage'] = dict(internal=internal,sd=sd)
        page.reload()
        expect(values.nth(1)).to_have_text(expected_internal)
        expect(values.nth(3)).to_have_text(expected_sd)
    report.pop('storage')
    page.reload()
    expect(values).to_have_text(['0.2.8','901 КіБ','0','—'])
    report['firmware'] = ''
    page.reload()
    expect(values).to_have_text(['—','—','0','—'])
    expect(record_time).to_have_count(0)
    assert not errors, errors
    browser.close()
    print('ok   live local Console Storage: old 3 metrics + SD, desktop/mobile, localized status, no timestamp, preference unchanged')
