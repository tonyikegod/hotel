// Admin console: the hotel guide (T77). Every list comes a page at a time from
// the server; nothing here decides who may do what, the server does.
const GUIDE_TABS = [['overview', 'Overview'], ['hotels', 'Hotels'], ['duplicates', 'Possible doubles'], ['claims', 'Ownership claims'], ['invites', 'Invitations'], ['imports', 'Imports'], ['audit', 'History'], ['security', 'Security']];
const GUIDE_QUEUES = { draft: 'New, not checked', contacts: 'Contacts to check', pins: 'Map pins to check', images: 'Photos to check', no_address: 'No street address', no_state: 'State not known', reviewed: 'Checked, not public', published: 'Public', archived: 'Archived', '': 'All records' };
function guideConsole() {
  return {
    tabs: GUIDE_TABS, queues: GUIDE_QUEUES, view: 'overview', o: null, rows: [], more: false, total: 0, working: false, err: '',
    queue: 'draft', state: '', find: '', after: [0], picked: [], rec: null, edit: {}, pin: { precision: 'building' }, contact: { kind: 'phone' },
    claimStatus: 'pending', held: [], inbox: [], imp: { kind: 'hotels', dry: true }, problems: null, invitesOn: false, perDay: 0, mfa: null, code: '', block: {}, photos: {},
    async init() { await this.go('overview'); },
    sure(q) { return window.confirm(q); },
    async call(method, path, body) { return this.api(method, '/guide' + path, body); },
    // act does one change, says how it went, and reloads what is on screen.
    async act(path, body, done) {
      if (this.working) return false;
      this.working = true;
      try { const r = await this.call('POST', path, body || {}); this.toast(r.next || done || 'Saved'); return r; }
      catch (e) { this.toast(e.message, true); return false; }
      finally { this.working = false; }
    },
    async go(v) { this.view = v; this.rows = []; this.rec = null; this.problems = null; this.after = [0]; this.picked = []; this.code = ''; await this.load(); },
    async load() {
      this.err = '';
      const at = this.after.at(-1);
      try {
        if (this.view === 'overview' || this.view === 'security') this.o = await this.call('GET', '/overview');
        if (this.view === 'hotels') {
          const r = await this.call('GET', '/hotels?' + new URLSearchParams({ queue: this.queue, state: this.state, q: this.find, after: at }));
          this.rows = r.hotels; this.total = r.total; this.more = r.hotels.length === r.size;
        }
        if (this.view === 'duplicates') this.page(await this.call('GET', '/duplicates?after=' + at));
        if (this.view === 'audit') this.page(await this.call('GET', '/audit?before=' + at));
        if (this.view === 'claims') { this.page((await this.call('GET', '/claims?status=' + this.claimStatus + '&before=' + at)).map(c => ({ ...c, evidence: '', callback: '', why: '', code: '', tenant: '' }))); this.held = (await this.call('GET', '/held')).map(h => ({ ...h, note: '', code: '' })); }
        if (this.view === 'invites') { const r = await this.call('GET', '/invites?before=' + at); this.page(r.invites); this.invitesOn = r.on; this.perDay = r.per_day; }
        if (this.view === 'imports') { const r = await this.call('GET', '/imports?before=' + at); this.page(r.imports); this.inbox = r.files; }
      } catch (e) { this.err = e.message; }
    },
    page(list) { this.rows = list; this.more = list.length === 50; },
    async next() { this.after.push(this.rows.at(-1).id); this.picked = []; await this.load(); window.scrollTo(0, 0); },
    async prev() { this.after.pop(); this.picked = []; await this.load(); window.scrollTo(0, 0); },
    async search() { this.after = [0]; this.picked = []; this.rec = null; await this.load(); },
    async move(to, all) {
      const n = all ? Math.min(500, this.total) : this.picked.length;
      if (!n || !this.sure((to === 'published' ? 'Show ' : 'Move ') + n + (n === 1 ? ' hotel' : ' hotels') + (to === 'published' ? ' to the public?' : ' to “' + to + '”?'))) return;
      const r = await this.act('/lifecycle', all ? { all: true, queue: this.queue, state: this.state, q: this.find, to } : { ids: this.picked, to });
      if (r) { this.toast(r.changed + ' of ' + r.asked + ' changed' + (r.changed < r.asked ? '. The rest need a state, or a “possible doubles” decision first' : '')); await this.search(); }
    },
    async open(id) {
      try { this.rec = await this.call('GET', '/hotels/' + id); } catch (e) { this.toast(e.message, true); return; }
      const r = this.rec; this.edit = { name: r.name, state: r.state, city: r.city, lga: r.lga, address: r.address, property_type: r.property_type };
      r.contacts.forEach(c => { c.how = c.note; c.sharedNote = ''; }); r.pins.forEach(p => { p.exact = p.precision === 'unknown' ? 'building' : p.precision; p.how = p.evidence; }); r.images.forEach(i => { i.right = i.note || i.licence; this.photo(i.id); });
      window.scrollTo(0, 0);
    },
    async photo(id) {
      if (this.photos[id]) return;
      const res = await fetch('/admin/api/guide/images/' + id, { headers: { Authorization: 'Bearer ' + this.token } });
      if (res.ok) this.photos[id] = URL.createObjectURL(await res.blob());
    },
    async change(path, body, done) { const id = this.rec?.id; if (await this.act(path, body, done)) { if (id) await this.open(id); else await this.load(); } },
    async decide(c, action) {
      if (!this.sure({ approve: 'Make ' + c.name + ' the owner of ' + c.hotel + '?', reject: 'Reject this claim?', suspend: 'Suspend this owner? Online booking stops at once.', restore: 'Give the hotel back to this owner?', link: 'Join this record to registered hotel ' + c.tenant + '?' }[action])) return;
      if (await this.act('/claims/' + c.id, { action, code: c.code, evidence: c.evidence, callback: c.callback, reason: c.why, tenant: c.tenant })) await this.load();
    },
    async document(f) {
      const res = await fetch('/admin/api/guide/evidence/' + f.id, { headers: { Authorization: 'Bearer ' + this.token } });
      if (!res.ok) return this.toast('The document could not be opened', true);
      const a = document.createElement('a'); a.href = URL.createObjectURL(await res.blob()); a.download = f.name; a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 5000);
    },
    async send(i) { if (this.sure('Send this paid SMS to ' + i.phone + '?\n\n' + i.text)) { await this.act('/invites/' + i.id + '/send', { confirm: 'send' }, 'Sent'); await this.load(); } },
    async runImport() { if (await this.act('/imports', this.imp, 'Waiting to start. It runs in the background')) await this.load(); },
    async startMFA() { try { this.mfa = await this.api('POST', '/mfa/start', {}); } catch (e) { this.toast(e.message, true); } },
    async confirmMFA() { try { await this.api('POST', '/mfa/confirm', { code: this.code }); this.mfa = null; this.code = ''; this.me.mfa = true; this.toast('Done. You will need the app each time you sign in'); } catch (e) { this.toast(e.message, true); } },
    when: s => fmtTime(s),
  };
}
