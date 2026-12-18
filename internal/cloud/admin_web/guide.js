// Admin console: the hotel guide (T77). Every list comes a page at a time from
// the server; nothing here decides who may do what, the server does.
const GUIDE_TABS = [['overview', 'Overview'], ['visits', 'Visitors'], ['hotels', 'Hotels'], ['publish', 'Publishing'], ['photos', 'Photos'], ['reports', 'Reports'], ['duplicates', 'Possible doubles'], ['claims', 'Ownership claims'], ['invites', 'Invitations'], ['imports', 'Imports'], ['audit', 'History'], ['security', 'Security']];
const GUIDE_QUEUES = { draft: 'New, not checked', contacts: 'Contacts to check', pins: 'Map pins to check', images: 'Photos to check', no_address: 'No street address', no_state: 'State not known', reviewed: 'Checked, not public', published: 'Public', archived: 'Archived', '': 'All records' };
function guideConsole() {
  return {
    tabs: GUIDE_TABS, queues: GUIDE_QUEUES, view: 'overview', o: null, rows: [], more: false, total: 0, working: false, err: '',
    queue: 'draft', state: '', find: '', after: [0], picked: [], rec: null, edit: {}, pin: { precision: 'building' }, contact: { kind: 'phone' },
    claimStatus: 'pending', held: [], inbox: [], imp: { kind: 'hotels', dry: true }, problems: null, invitesOn: false, perDay: 0, mfa: null, code: '', block: {}, photos: {}, right: '', answered: false, v: null, span: 30, rank: 'opened', p: null, group: 'eligible', basis: '', farWhy: '', refused: [], vstate: '', top: [], skip: 0,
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
    async go(v) { this.view = v; this.rows = []; this.rec = null; this.problems = null; this.after = [0]; this.picked = []; this.code = ''; this.refused = []; await this.load(); },
    async load() {
      this.err = '';
      const at = this.after.at(-1);
      try {
        if (this.view === 'overview' || this.view === 'security') this.o = await this.call('GET', '/overview');
        if (this.view === 'visits') { this.v = await this.call('GET', '/visits?days=' + this.span); this.skip = 0; await this.ranking(); }
        if (this.view === 'hotels') {
          const r = await this.call('GET', '/hotels?' + new URLSearchParams({ queue: this.queue, state: this.state, q: this.find, after: at }));
          this.rows = r.hotels; this.total = r.total; this.more = r.hotels.length === r.size;
        }
        if (this.view === 'publish') { const r = await this.call('GET', '/publishing?' + new URLSearchParams({ group: this.group, state: this.state, after: at })); this.p = r; this.rows = r.hotels; this.more = r.hotels.length === r.size; }
        if (this.view === 'photos') { const r = await this.call('GET', '/photos?' + new URLSearchParams({ state: this.state, after: at })); this.rows = r.photos; this.total = r.total; this.more = r.photos.length === 24; r.photos.forEach(p => this.photo(p.id)); }
        if (this.view === 'reports') this.page((await this.call('GET', '/reports?after=' + at + (this.answered ? '&done=1' : ''))).map(r => ({ ...r, say: '' })));
        if (this.view === 'duplicates') this.page(await this.call('GET', '/duplicates?after=' + at));
        if (this.view === 'audit') this.page(await this.call('GET', '/audit?before=' + at));
        if (this.view === 'claims') { this.page((await this.call('GET', '/claims?status=' + this.claimStatus + '&before=' + at)).map(c => ({ ...c, evidence: '', callback: '', why: '', code: '', tenant: '' }))); this.held = (await this.call('GET', '/held')).map(h => ({ ...h, note: '', code: '' })); }
        if (this.view === 'invites') { const r = await this.call('GET', '/invites?before=' + at); this.page(r.invites); this.invitesOn = r.on; this.perDay = r.per_day; }
        if (this.view === 'imports') { const r = await this.call('GET', '/imports?before=' + at); this.page(r.imports); this.inbox = r.files; }
      } catch (e) { this.err = e.message; }
    },
    // ---- visitors
    async ranking(skip = 0) { try { this.top = await this.call('GET', '/visits/hotels?' + this.asked() + '&skip=' + skip); this.skip = skip; } catch (e) { this.toast(e.message, true); } },
    asked() { return new URLSearchParams({ days: this.span, sort: this.rank, state: this.vstate }); },
    versus(k) {
      const a = this.v.now[k] || 0, b = this.v.before[k] || 0;
      if (!b) return a ? 'None in the period before' : '';
      const p = Math.round((a - b) * 100 / b);
      return p === 0 ? 'Same as the period before' : Math.abs(p) + '% ' + (p > 0 ? 'more' : 'fewer') + ' than before';
    },
    share(n, list) { const all = list.reduce((x, r) => x + r.n, 0); return all ? Math.round(n * 100 / all) + '%' : ''; },
    tall(list, key = 'n') { return Math.max(1, ...list.map(r => r[key])); },
    // Every day of the period, with 0 where nobody came.
    daysAll() {
      const have = Object.fromEntries(this.v.days.map(d => [d.day, d])), out = [];
      for (let d = new Date(this.v.from + 'T12:00:00Z'), end = new Date(this.v.to + 'T12:00:00Z'); d <= end; d.setUTCDate(d.getUTCDate() + 1)) { const k = d.toISOString().slice(0, 10); out.push(have[k] || { day: k, visitors: 0, pages: 0 }); }
      return out;
    },
    hours() { const have = Object.fromEntries(this.v.hour.map(h => [+h.name, h.n])); return Array.from({ length: 24 }, (_, h) => ({ h, n: have[h] || 0 })); },
    busiest() { const t = [...this.hours()].sort((a, b) => b.n - a.n)[0]; return t.n ? 'Busiest: ' + t.h + ':00 to ' + (t.h + 1) % 24 + ':00' : 'No visits yet'; },
    steps() { const n = this.v.now, a = n.visitor || 0; return [['Visited the site', a], ['Searched', n['Searched'] || 0], ['Opened a hotel', n['Opened a hotel'] || 0], ['Tapped Call', n['Tapped Call'] || 0], ['Tapped Directions', n['Tapped Directions'] || 0], ['Used my location', n['Used my location'] || 0], ['Started a claim', n['Started a claim'] || 0]]; },
    async csv() {
      const res = await fetch('/admin/api/guide/visits.csv?' + this.asked(), { headers: { Authorization: 'Bearer ' + this.token } });
      if (!res.ok) return this.toast('The file could not be made', true);
      const a = document.createElement('a'); a.href = URL.createObjectURL(await res.blob()); a.download = 'hotel-visits-' + this.v.to + '.csv'; a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 5000);
    },
    page(list) { this.rows = list; this.more = list.length === 50; },
    async next() { this.after.push(this.rows.at(-1).id); this.picked = []; await this.load(); window.scrollTo(0, 0); },
    async prev() { this.after.pop(); this.picked = []; await this.load(); window.scrollTo(0, 0); },
    async search() { this.after = [0]; this.picked = []; this.rec = null; await this.load(); },
    async move(to) {
      const n = this.picked.length;
      if (!n || !this.sure('Move ' + n + (n === 1 ? ' hotel' : ' hotels') + ' to “' + to + '”?')) return;
      const r = await this.act('/lifecycle', { ids: this.picked, to });
      if (r) { this.toast(r.changed + ' of ' + r.asked + ' changed'); await this.search(); }
    },
    async open(id) {
      try { this.rec = await this.call('GET', '/hotels/' + id); } catch (e) { this.toast(e.message, true); return; }
      const r = this.rec; this.edit = { name: r.name, state: r.state, city: r.city, lga: r.lga, address: r.address, property_type: r.property_type, keep: false };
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
    // Photos seen together can be answered together, with one permission.
    async answer(approve) {
      const n = this.picked.length;
      if (!n || !this.sure((approve ? 'Show ' : 'Reject ') + n + (n === 1 ? ' photo' : ' photos') + (approve ? ' to the public?' : '?'))) return;
      if (await this.act('/photos', { ids: this.picked, approve, licence: this.right }, approve ? 'Approved' : 'Rejected')) { this.picked = []; await this.load(); }
    },
    whyText: k => ({ closed: 'It has closed down', contact: 'The phone number is wrong', place: 'The address or map is wrong', photo: 'A photo is not of this hotel', fake: 'It is not a real hotel', mine: 'They work there and want it corrected or removed', other: 'Something else' })[k] || k,
    // ---- publishing: the server decides who is eligible; a person says why
    async published(r) {
      this.refused = r.refused || []; this.picked = [];
      this.toast(this.number(r.changed) + (r.changed === 1 ? ' hotel is' : ' hotels are') + ' public now' + (this.refused.length ? '. ' + this.number(this.refused.length) + ' were not: see why' : '') + (r.left ? '. ' + this.number(r.left) + ' left' : ''));
      this.after = [0]; await this.load();
    },
    async publish() { const n = this.picked.length; if (!this.sure('Show ' + n + (n === 1 ? ' hotel' : ' hotels') + ' to the public, as directory only?\n\nReason: ' + this.basis)) return; const r = await this.act('/lifecycle', { ids: this.picked, to: 'published', basis: this.basis }); if (r) await this.published(r); },
    async publishNext() { if (!this.sure('Show ' + this.number(Math.min(this.p.most, this.p.eligible)) + ' hotels' + (this.state ? ' in ' + this.state : '') + ' to the public, as directory only?\n\nReason: ' + this.basis)) return; const r = await this.act('/publish-next', { state: this.state, basis: this.basis }); if (r) await this.published(r); },
    async far() { if (!this.sure('Say that ' + this.number(Math.min(this.p.most, this.p.far)) + ' pairs of like names, in different towns and streets, are different hotels?')) return; const r = await this.act('/duplicates/far', { basis: this.farWhy }); if (r) { this.toast(this.number(r.changed) + ' pairs settled' + (r.left ? ', ' + this.number(r.left) + ' left' : '')); await this.load(); } },
    kept() { const f = (this.rec.fixed || '').split(',').filter(Boolean); return f.length ? 'Set here, so imports leave these alone: ' + f.map(x => ({ lga: 'LGA', city: 'town', type: 'kind' })[x] || x).join(', ') + '.' : 'What you change here, imports will leave alone. The rest follows the source.'; },
    async settle(r, how) {
      if (how === 'hide' && !this.sure('Take ' + r.hotel + ' off the public site?')) return;
      if (await this.act('/reports/' + r.id, { fixed: how === 'fixed', hide: how === 'hide', answer: r.say })) await this.load();
    },
    async undo(i) {
      if (!this.sure('Undo this import of ' + i.file + '?\n\n' + { hotels: 'Every hotel it brought in is archived and leaves the public site. Hotels that have joined or are being claimed stay. Details it changed on older hotels are kept.', images: 'Every photo it brought in is taken off the public site.', contacts: 'Contacts nobody has approved yet are rejected. Approved ones stay.' }[i.kind] + '\n\nNothing is deleted. Importing the file again brings it back.')) return;
      const r = await this.act('/imports/' + i.id + '/undo'); if (r) { this.toast(this.number(r.changed) + ' taken back'); await this.load(); }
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
