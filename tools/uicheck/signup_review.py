"""Check the signup review at common mobile, tablet and desktop widths."""
import sys

from playwright.sync_api import expect, sync_playwright


def check(browser, base):
    page = browser.new_page()
    for width in (320, 390, 600, 768, 960, 961, 1280, 1920):
        page.set_viewport_size({"width": width, "height": 900})
        for photos in (0, 1, 5, 6):
            page.goto(f"{base}/signup?photos={photos}", wait_until="load")
            expect(page.get_by_role("heading", name="Check and create")).to_be_visible()
            expect(page.locator(".review > section")).to_have_count(4)
            expect(page.locator(".review img")).to_have_count(photos)
            expect(page.get_by_role("button", name="Create hotel")).to_be_visible()
            expect(page.get_by_role("button", name="Back")).to_be_visible()
            if photos:
                expect(page.get_by_alt_text("Cover photo")).to_be_visible()
                assert page.locator(".review img").evaluate_all(
                    "(imgs) => imgs.every(i => i.complete && i.naturalWidth > 0)"
                ), f"photos did not load: {width}px, {photos} photos"
            else:
                expect(page.get_by_text("None yet.", exact=False)).to_be_visible()
            problems = page.evaluate("""() => {
                const panel = document.querySelector('.signup .wizard');
                const outer = panel.getBoundingClientRect();
                const form = document.querySelector('#wizard').getBoundingClientRect();
                const errors = [];
                for (const el of document.querySelectorAll(
                    '.review, .review section, .review dl, .review dd, .review img'
                )) {
                    const box = el.getBoundingClientRect();
                    if (box.left < form.left - 1 || box.right > form.right + 1 ||
                        box.left < outer.left - 1 || box.right > outer.right + 1 ||
                        el.scrollWidth > el.clientWidth + 1) {
                        errors.push(el.tagName + '.' + el.className);
                    }
                }
                for (const el of document.querySelectorAll('.wizard .go button')) {
                    const box = el.getBoundingClientRect();
                    if (box.left < outer.left - 1 || box.right > outer.right + 1 ||
                        el.scrollWidth > el.clientWidth + 1) {
                        errors.push('button: ' + el.textContent);
                    }
                }
                if (document.documentElement.scrollWidth > innerWidth + 1) {
                    errors.push('page width');
                }
                return errors;
            }""")
            assert not problems, f"{width}px, {photos} photos: {problems}"
    page.close()


if __name__ == "__main__":
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch()
        check(browser, sys.argv[1])
        browser.close()
