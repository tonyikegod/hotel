"""Offline browser regression with the real console and synthetic API replies."""
from pathlib import Path
from urllib.parse import urlparse
import os
from playwright.sync_api import sync_playwright

root = Path(__file__).resolve().parents[2]
web = root / 'internal/cloud/admin_web'
assets = root / 'internal/staffapi/web'
settings = dict(price_per_room_kobo=150000, minimum_kobo=750000, extra_after=50,
                extra_room_kobo=100000, year_months=10, founding_hotels=10,
                founding_days=30, founding_left=5, count_highest=True,
                trial_days=30, grace_days=3)
base = 'https://console.invalid/admin/'
prices = base + '#/money?kind=prices'


def run(browser, width, theme):
    page = browser.new_page(viewport=dict(width=width, height=700), color_scheme=theme)
    page.set_default_timeout(8000)
    errors, writes = [], []
    page.on('pageerror', lambda e: errors.append(str(e)))
    page.add_init_script("sessionStorage.setItem('hms_admin','fixture')")
    page.on('dialog', lambda d: d.dismiss())
    failed = False

    def reply(route):
        nonlocal failed
        u = urlparse(route.request.url)
        if u.hostname != 'console.invalid' or not u.path.startswith('/admin/'):
            return route.abort()
        path = u.path[len('/admin/'):]
        if path.startswith('api/'):
            if route.request.method != 'GET':
                writes.append(path)
            if path == 'api/billing/settings' and not failed:
                failed = True
                return route.fulfill(status=503, json={'error': 'Please retry'})
            data = {'api/me': {'role': 'super', 'email': 'test@example.invalid',
                               'can': {'all': True, 'money': True}},
                    'api/billing/settings': settings, 'api/directory': {'days': 2},
                    'api/views': [], 'api/delivery': {'ways': [], 'names': []},
                    'api/billing/preview': {'examples': [], 'hotels': 1, 'rooms': 1,
                                            'now_kobo': 100, 'new_kobo': 200}}
            return route.fulfill(json=data.get(path, {}))
        f = assets / path[7:] if path.startswith('assets/') else web / (path or 'index.html')
        if f.is_file() and root in f.resolve().parents:
            return route.fulfill(path=f)
        route.abort()

    page.route('**/*', reply)
    try:
        page.goto(prices)
        page.get_by_role('button', name='Try again', exact=True).first.click()
        price = page.locator('input[x-model="set_.price"]')
        price.fill('')
        preview = page.get_by_text('See what it brings in', exact=True)
        preview.click()
        assert not writes and not price.evaluate('e => e.validity.valid')
        price.fill('1700')
        preview.click()
        page.get_by_text('Nothing is saved yet.').wait_for()
        price.fill('1800')
        page.get_by_text('Nothing is saved yet.').wait_for(state='detached')
        page.evaluate("location.hash = '#/delivery'")
        page.wait_for_url(prices)
        assert price.input_value() == '1800'
        assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
        page.close()
        page = browser.new_page(viewport=dict(width=width, height=800), color_scheme=theme)
        page.set_default_timeout(8000)
        page.on('pageerror', lambda e: errors.append(str(e)))
        page.add_init_script("sessionStorage.setItem('hms_admin','fixture')")
        page.on('dialog', lambda d: d.dismiss())
        page.route('**/*', reply)
        page.goto(base + '#/delivery')
        page.get_by_role('button', name='Change', exact=True).first.click()
        field = page.locator('dialog[open] input').first
        field.fill('Synthetic')
        field.press('Escape')
        assert field.input_value() == 'Synthetic'
        assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
        assert writes == ['api/billing/preview'], writes
        assert not errors, errors[:2]
        print(width, theme, 'OK')
    except Exception:
        print(errors[:2], page.locator('body').inner_text()[:220])
        raise
    finally:
        page.close()


if __name__ == '__main__':
    with sync_playwright() as pw:
        browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM'))
        for width in (320, 390, 768, 1280, 1920):
            for theme in ('light', 'dark'):
                run(browser, width, theme)
        browser.close()
