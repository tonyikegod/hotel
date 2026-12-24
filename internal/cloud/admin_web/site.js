// Admin console: search engines and adverts (T80). The server checks every
// value; this screen only collects them.
const VERIFY = [['google', 'Google Search Console', 'Choose “HTML tag” there'], ['bing', 'Bing Webmaster Tools', 'Choose “HTML Meta Tag”'], ['facebook', 'Facebook domain', 'In Business settings, Domains'], ['yandex', 'Yandex', ''], ['pinterest', 'Pinterest', '']];
const TRACK = [['ga', 'Google Analytics', 'G-XXXXXXXXXX', 'Who visits and from where'], ['gads', 'Google Ads', 'AW-XXXXXXXXXX', 'Which Google adverts work'],
  ['gads_list', 'Google Ads label: List your hotel', 'Optional', 'From the conversion’s code, the part after the /'], ['gads_call', 'Google Ads label: Call', 'Optional', 'The same, for taps on Call'],
  ['meta', 'Facebook and Instagram pixel', '15 or 16 digits', 'In Meta Events Manager'], ['tiktok', 'TikTok pixel', '20 letters and digits', 'In TikTok Ads Manager, Events'], ['bing', 'Microsoft (Bing) Ads tag', 'Digits only', 'The UET tag ID']];
const SOCIAL = [['facebook', 'Facebook', 'https://facebook.com/…'], ['instagram', 'Instagram', 'https://instagram.com/…'], ['tiktok', 'TikTok', 'https://tiktok.com/@…'], ['x', 'X (Twitter)', 'https://x.com/…'], ['youtube', 'YouTube', 'https://youtube.com/@…'], ['linkedin', 'LinkedIn', 'https://linkedin.com/company/…']];
function siteConsole() {
  return {
    f: null, pages: [], at: '/', home: '', brand: '', picture: '', own: false, guide: false, server: false, updated: '', working: false, dirty: false, err: '',
    async init() { try { this.take(await this.api('GET', '/site')); } catch (e) { this.err = e.message; } },
    take(r) {
      const s = r.settings, all = (list, from) => Object.fromEntries(list.map(x => [x[0], from[x[0]] || '']));
      this.pages = r.pages; this.home = r.home; this.brand = r.brand; this.picture = r.picture; this.own = !!s.picture; this.guide = r.guide; this.server = r.indexnow_server; this.updated = s.updated;
      // Words kept for a page that isn't shown now are sent back as they are.
      const pages = { ...s.pages };
      for (const p of r.pages) pages[p.path] = { title: '', desc: '', ...s.pages[p.path] };
      this.f = { pages, verify: all(VERIFY, s.verify), track: all(TRACK, s.track), social: all(SOCIAL, s.social), indexnow: s.indexnow, keep_bare: !!s.keep_bare };
      this.dirty = false; this.err = '';
    },
    title(p) { return this.f.pages[p.path].title.trim() || p.own.title; },
    desc(p) { return this.f.pages[p.path].desc.trim() || p.own.desc; },
    async save() {
      this.working = true; this.err = '';
      try { this.take(await this.api('POST', '/site', this.f)); this.toast('Saved. New visitors see it now.'); }
      catch (e) { this.err = e.message; this.toast(e.message, true); } finally { this.working = false; }
    },
    // The picture is kept at once, and leaves unsaved words alone.
    async pic(send) {
      this.working = true;
      try { const r = await send(); this.picture = r.picture; this.own = !!r.settings.picture; this.toast('Picture changed. WhatsApp and Facebook may show the old one for some days.'); }
      catch (e) { this.toast(e.message, true); } finally { this.working = false; }
    },
    async upload(e) {
      const file = e.target.files[0]; e.target.value = ''; if (!file) return;
      if (file.size > 8e6) return this.toast('That picture is too large. Use one under 8 MB.', true);
      await this.pic(async () => {
        const res = await fetch('/admin/api/site/picture', { method: 'POST', headers: { Authorization: 'Bearer ' + this.token }, body: file }), r = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(r.error || 'The picture could not be saved'); return r;
      });
    },
    unpic() { return this.pic(() => this.api('DELETE', '/site/picture')); },
  };
}
