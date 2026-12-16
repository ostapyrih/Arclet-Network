"""Run against the full web build on a disposable LOCAL Arclet Network database."""
import os
from pathlib import Path
import secrets

from playwright.sync_api import expect, sync_playwright
from identity import PORT, send
from account_settings import cli_request

BASE = f'http://127.0.0.1:{PORT}'
URL = BASE + '/id/account/'
SHOTS = os.getenv('ARCLET_SETTINGS_SCREENSHOTS')
PASSWORD = 'local-test-' + secrets.token_hex(8)
UPDATED = 'local-updated-' + secrets.token_hex(8)

strings = {
    'en': dict(title='Account settings', profile='Profile', security='Security', cli='CLI access',
               sign_in='Sign in', signed_out='Your session expired. Sign in again.', save='Save changes',
               saved='Profile saved.', cancel='Cancel', current='Current password', new='New password',
               confirm='Confirm new password', change='Change password', login_title='Sign in to Arclet ID',
               mismatch='The new passwords do not match.', invalid_current='The current password is incorrect.',
               too_long='Use a new password of 10–63 UTF-8 bytes.', success='Password changed.',
               code='Code from your terminal', cli_code='Enter terminal code', approval='Confirm sign-in', revoke='Revoke', revoked='No active sessions.'),
    'uk': dict(title='Налаштування акаунта', profile='Профіль', security='Безпека', cli='Доступ до CLI',
               sign_in='Увійти', signed_out='Сеанс завершився. Увійдіть знову.', save='Зберегти зміни',
               saved='Зміни профілю збережено.', cancel='Скасувати', current='Поточний пароль', new='Новий пароль',
               confirm='Підтвердження пароля', change='Змінити пароль', login_title='Увійти в Arclet ID',
               mismatch='Нові паролі не збігаються.', invalid_current='Поточний пароль неправильний.',
               too_long='Новий пароль має займати 10–63 байти UTF-8.', success='Пароль змінено.',
               code='Код із термінала', cli_code='Ввести код із термінала', approval='Підтвердити вхід', revoke='Відкликати', revoked='Активних сеансів немає.'),
}


def login(page, nick, text):
    expect(page.get_by_role('heading', name=text['login_title'])).to_be_visible()
    page.locator('input[name=nick]').fill(nick)
    page.locator('input[name=password]').fill(PASSWORD)
    page.get_by_role('button', name=text['sign_in'], exact=True).click()


def view(page, text, tab):
    page.get_by_role('navigation', name=text['title']).get_by_role('link', name=text[tab]).click()
    expect(page).to_have_url(URL + ('' if tab == 'profile' else '?tab=' + tab))


def check_layout(page):
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    assert page.locator('.account-settings-nav').evaluate("""
        nav => [...nav.children].every(a => {
          const outer = nav.getBoundingClientRect(), item = a.getBoundingClientRect()
          return item.left >= outer.left && item.right <= outer.right && item.height >= 44
        })
    """)


def main():
    with sync_playwright() as pw:
        browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM', '/usr/bin/chromium'), args=['--no-sandbox'])
        for locale, tests in strings.items():
            text = strings[locale]
            nick = 'Preview' + secrets.token_hex(5)
            initial = 'arclet@example.test'
            send('register', {'nick':nick, 'password':PASSWORD, 'email':initial})
            context = browser.new_context(viewport={'width':1280,'height':920})
            second = browser.new_context(viewport={'width':390,'height':900})
            for ctx in (context, second):
                ctx.add_init_script(f"localStorage.setItem('arclet-language','{locale}');"
                    "window.signInFlashes=0;new MutationObserver(()=>{if(document.querySelector('.identity input[name=nick]'))"
                    "window.signInFlashes++}).observe(document,{subtree:true,childList:true});")
                # The tested website and ID operations remain same-origin. Offline this fixture does not need Store/CDN assets.
                ctx.route('**/*',lambda route: route.continue_() if route.request.url.startswith(BASE+'/') else route.abort())
            errors = []
            page = context.new_page()
            page.on('pageerror',lambda error: errors.append(str(error)))
            peer = second.new_page()
            peer.goto(URL+'?tab=security')
            login(peer,nick,text)
            expect(peer.get_by_role('button',name=text['change'],exact=True)).to_be_visible()
            page.goto(URL)
            login(page,nick,text)
            name = page.locator('#account-name')
            email = page.locator('#account-email')
            save = page.get_by_role('button',name=text['save'],exact=True)
            cancel = page.get_by_role('button',name=text['cancel'],exact=True)
            expect(name).to_have_value('')
            expect(email).to_have_value(initial)
            expect(page.locator('.account-identity strong')).to_have_text('@'+nick)
            expect(page.locator('.account-settings-nav a[href="/profile/"]')).to_have_count(0)
            expect(save).to_be_disabled()
            expect(cancel).to_be_disabled()
            name.fill('  Олексій 🦊  ')
            expect(save).to_be_enabled()
            cancel.click()
            expect(name).to_have_value('')
            name.fill('Олексій 🦊')
            view(page,text,'security')
            page.go_back()
            expect(name).to_have_value('Олексій 🦊')
            expect(save).to_be_enabled()
            email.fill('not-an-email')
            save.click()
            expect(email).to_have_attribute('aria-invalid','true')
            email.fill('')
            save.click()
            expect(page.get_by_text(text['saved'],exact=True)).to_be_visible()
            expect(save).to_be_disabled()
            page.reload()
            expect(name).to_have_value('Олексій 🦊')
            expect(email).to_have_value('')
            assert page.evaluate('window.signInFlashes')==0
            email.fill(initial)
            save.click()
            expect(page.get_by_text(text['saved'],exact=True)).to_be_visible()
            for width in (320,390,430,720,1280):
                page.set_viewport_size({'width':width,'height':920})
                for tab in ('profile','security','cli'):
                    view(page,text,tab)
                    expect(page.get_by_role('navigation',name=text['title']).get_by_role('link',name=text[tab])).to_have_attribute('aria-current','page')
                    check_layout(page)
                    assert page.evaluate('window.signInFlashes')==0
                    if SHOTS and locale=='uk' and width in (390,1280):
                        page.screenshot(path=Path(SHOTS)/f'settings-actual-{tab}-{width}.png',full_page=True)

            view(page,text,'security')
            current = page.locator('#account-pw-current')
            new = page.locator('#account-pw-new')
            confirm = page.locator('#account-pw-confirm')
            change = page.get_by_role('button',name=text['change'],exact=True)
            expect(change).to_be_disabled()
            current.fill(PASSWORD)
            page.get_by_role('button',name=text['current']+':',exact=False).click()
            expect(current).to_have_attribute('type','text')
            page.get_by_role('button',name=text['current']+':',exact=False).click()
            expect(current).to_have_attribute('type','password')
            new.fill('я'*32)
            confirm.fill('я'*32)
            change.click()
            expect(page.get_by_text(text['too_long'],exact=False)).to_be_visible()
            new.fill(UPDATED)
            confirm.fill('mismatched-new-password')
            change.click()
            expect(page.get_by_text(text['mismatch'],exact=True)).to_be_visible()
            confirm.fill(UPDATED)
            current.fill('wrong-local-password')
            change.click()
            expect(page.get_by_text(text['invalid_current'],exact=True)).to_be_visible()
            current.fill(PASSWORD)
            change.click()
            expect(page.get_by_role('status').get_by_text(text['success'],exact=False)).to_be_visible()
            expect(current).to_have_value('')
            expect(new).to_have_value('')
            expect(confirm).to_have_value('')
            page.reload()
            expect(current).to_be_visible()
            assert page.evaluate('window.signInFlashes')==0
            peer.locator('#account-pw-current').fill(PASSWORD)
            peer.locator('#account-pw-new').fill(UPDATED)
            peer.locator('#account-pw-confirm').fill(UPDATED)
            peer.get_by_role('button',name=text['change'],exact=True).click()
            expect(peer.get_by_text(text['signed_out'],exact=True)).to_be_visible()
            expect(peer.get_by_role('heading',name=text['login_title'])).to_be_visible()

            view(page,text,'cli')
            page.get_by_role('link',name=text['cli_code']).click()
            expect(page).to_have_url(BASE+'/developer/cli/')
            expect(page.get_by_role('textbox',name=text['code'],exact=True)).to_have_value('')
            assert page.evaluate('window.signInFlashes')==0
            code = cli_request('start', {})
            page.get_by_role('textbox',name=text['code'],exact=True).fill(code['code'])
            page.get_by_role('button',name=text['approval'],exact=True).click()
            expect(page.get_by_role('status').get_by_text('Sign-in confirmed.' if locale=='en' else 'Вхід підтверджено.',exact=False)).to_be_visible()
            # The terminal poll exchanges approval for the 30 day session.
            assert cli_request('poll', {'ticket':code['ticket']})['nick']==nick
            page.goto(URL+'?tab=cli')
            page.get_by_role('button',name=text['revoke'],exact=True).click()
            expect(page.get_by_text(text['revoked'],exact=True)).to_be_visible()
            assert not errors,errors
            context.close()
            second.close()
        browser.close()
    print('Account Profile, Security, CLI, sign-in isolation and settings route verified in EN/UK at 320–1280 px')


if __name__ == '__main__':
    main()
