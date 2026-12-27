// The console's directory screens: records, photos, imports, publishing,
// review, follow-up and visitors (T77, T88). Every list is a numbered page
// from the server; nothing here decides who may do what, the server does.
const QUEUES = { '': 'All records', published: 'Public', draft: 'New, not checked', reviewed: 'Checked, not public', no_address: 'No street address', no_state: 'State not known', doubles: 'Possible doubles', contacts: 'Phone numbers to check', pins: 'Map pins to check', images: 'Photos to check', no_photos: 'No photos', addressed: 'With a street address', phoned: 'With an approved phone', pinned: 'With an approved map pin', pictured: 'With an approved photo', claimed: 'With an approved owner', joined: 'Registered on ghms.ng', archived: 'Archived' };
const KINDS = { exterior: 'Outside', entrance: 'Entrance', reception: 'Reception', room_standard: 'Standard room', room_deluxe: 'Deluxe room', room_executive: 'Executive room', suite: 'Suite', room: 'Bedroom, kind not said', bathroom: 'Bathroom', restaurant: 'Restaurant', bar: 'Bar', pool: 'Swimming pool', conference: 'Conference hall', event: 'Event hall', gym: 'Gym', parking: 'Parking', garden: 'Garden', facility: 'Other facility' };
const PHOTO_ONLY = { '': 'All photos', ready: 'Can be published', bare: 'No permission yet', permitted: 'Covered by a permission', plain: 'Kind not known', shared: 'Same picture at other hotels', repeated: 'Same picture twice at a hotel', poor: 'Small or blurred', graphic: 'May be a logo or drawing', missing: 'File missing', corrupt: 'File damaged' };
const PACT = { approve: ['Publish', 'Publishing', 'published'], reject: ['Reject', 'Rejecting', 'rejected'], unpublish: ['Unpublish', 'Unpublishing', 'taken off the site'], undo: ['Undo', 'Putting back', 'put back'] };
const STATUS = { staged: 'Waiting', approved: 'Published', rejected: 'Rejected' };
const HOW = { letter: 'Signed letter', email: 'Email', message: 'WhatsApp or SMS message', contract: 'Contract', licence: 'Published licence' };
const BLOCKED = { permission: 'No permission written down', file: 'File missing on the server', shared: 'Same picture at another hotel', double: 'Hotel may be a double', archived: 'Hotel is archived' };
const PJOB = { queued: ['Waiting', 'blue'], running: ['Working', 'blue'], stopped: ['Paused', 'warn'], failed: ['Failed', 'bad'], done: ['Finished', 'good'] };
// what the worker's own numbers say: speed, time worked, when it should end
const jobTime = j => {
  const at = j.ok + j.skipped + j.failed, sec = j.worked_ms / 1000, speed = sec > .3 ? at / sec : 0, on = ['queued', 'running'].includes(j.status), left = speed && on ? (j.total - at) / speed : 0;
  const say = s => s < 1 ? 'under 1 second' : s < 60 ? plural(Math.round(s), 'second') : s < 3600 ? Math.floor(s / 60) + ' min ' + Math.round(s % 60) + ' s' : Math.floor(s / 3600) + ' h ' + Math.round(s % 3600 / 60) + ' min';
  return [['Speed', speed ? number(Math.round(speed)) + ' a second' : '–'], ['Time worked', say(sec)], ['Should end', on ? left ? 'in ' + say(left) : 'soon' : 'ended'], ['Last saved point', j.beat_at ? fmtTime(j.beat_at) : 'not yet'], ['Hotels updated', j.hotels === undefined ? '…' : number(j.hotels)]];
};
const STAGES = { discovered: 'Found', checked: 'Phone checked', ready: 'Ready to contact', contacted: 'Contacted', interested: 'Interested', started: 'Started a claim', proved: 'Proved the phone', approved: 'Owner approved', registered: 'Registered', not_interested: 'Not interested' };
const IMPORT_KIND = { hotels: 'Hotels', contacts: 'Contacts', images: 'Photos' };
const JOB = { queued: ['Waiting', 'blue'], running: ['Running', 'blue'], done: ['Finished', 'good'], failed: ['Stopped', 'bad'] };
const WHY = { closed: 'It has closed down', contact: 'The phone number is wrong', place: 'The address or map is wrong', photo: 'A photo is not of this hotel', fake: 'It is not a real hotel', mine: 'They work there and want it changed', other: 'Something else' };

// ---- private photos ----
// A photo needs the sign-in, so it is fetched when it comes into view, at most
// four at a time. The last 120 stay in memory; older ones are let go.
const shots = new Map(), shotLine = []; let shotsNow = 0;
function shotWork(token) {
  while (shotsNow < 4 && shotLine.length) {
    const job = shotLine.shift(); if (!job.el.isConnected) continue;
    shotsNow++;
    fetch('/admin/api/guide/images/' + job.key, { headers: { Authorization: 'Bearer ' + token }, signal: job.ctl.signal })
      .then(r => { if (!r.ok) throw new Error('gone'); return r.blob(); })
      .then(b => {
        const url = URL.createObjectURL(b); shots.set(job.key, url); job.el.src = url; job.el.alt = job.alt;
        if (shots.size > 120) { const [k, u] = shots.entries().next().value; shots.delete(k); URL.revokeObjectURL(u); }
      })
      .catch(e => { if (e.name !== 'AbortError') { job.el.removeAttribute('src'); job.el.alt = 'This photo could not be opened'; } })
      .finally(() => { shotsNow--; shotWork(token); });
  }
}
document.addEventListener('alpine:init', () => {
  // x-shot="[id, what it shows, large]"
  Alpine.directive('shot', (el, { expression }, { evaluateLater, effect, cleanup }) => {
    const get = evaluateLater(expression); let ctl = null, near = null, want = '';
    effect(() => get(([id, alt, large]) => {
      const key = id + (large ? '?large=1' : ''); if (key === want) return; want = key;
      if (ctl) ctl.abort(); if (near) near.disconnect(); ctl = new AbortController(); const mine = ctl;
      const go = () => {
        const have = shots.get(key);
        if (have) { shots.delete(key); shots.set(key, have); el.src = have; el.alt = alt; return; }
        shotLine.push({ el, key, alt, ctl: mine }); shotWork(sessionStorage.getItem('hms_admin') || '');
      };
      near = new IntersectionObserver(l => { if (l.some(x => x.isIntersecting)) { near.disconnect(); go(); } }, { rootMargin: '300px' }); near.observe(el);
    }));
    cleanup(() => { if (ctl) ctl.abort(); if (near) near.disconnect(); });
  });
});

// ticks: rows chosen on this page, forgotten when the page changes.
function ticks(rows) { return { picked: [], all_(d) { return (d && d[rows] || []).length > 0 && this.picked.length === d[rows].length; }, tickAll(d, on) { this.picked = on ? d[rows].map(r => r.id) : []; }, got() { this.picked = []; } }; }
const towns = { list: [], of: null, async townsOf(state) { if (this.of === state) return; this.of = state; this.list = []; if (state) try { this.list = await this.api('GET', '/guide/towns?' + query({ state })); } catch (e) { /* the town box stays empty */ } } };

// ---- directory ----
function directory() { return { ...feed(p => p.rec ? null : '/guide/hotels?' + query({ queue: p.queue, state: p.state, city: p.city, q: p.q, sort: p.sort, page: p.page || 1, size: 25 })), ...ticks('hotels'), ...towns, QUEUES, FIX, o: null, fix: null,
  async start() { this.townsOf(this.p.state); this.$watch('route', () => this.townsOf(this.p.state)); const old = kept.get('/guide/overview'); if (old) this.o = old.data; try { this.o = await this.api('GET', '/guide/overview'); keep('/guide/overview', this.o); } catch (e) { /* the list still works */ } },
  async mend() { const f = this.fix, p = this.p, r = await this.act('/guide/fix', { ...(f.all ? { all: true, queue: p.queue || '', state: p.state || '', city: p.city || '', q: p.q || '' } : { ids: f.ids }), what: f.what, value: f.value }, 'Changed'); if (r) { this.fix = null; this.toast(plural(r.changed, 'record') + ' changed'); this.reload(); } },
  async lookUp() { const r = await this.act('/guide/checks', { ids: this.picked }, 'In line'); if (r) this.toast(plural(r.queued, 'hotel') + ' in line for the checker'); },
  async move(to, whole) {
    const n = whole ? Math.min(500, this.d.total) : this.picked.length; if (!n) return;
    if (!await this.ask(to === 'archived' ? 'Archive ' + plural(n, 'record') + '?' : 'Mark ' + plural(n, 'record') + ' as checked?', to === 'archived' ? 'They leave the public site. Nothing is deleted.' : 'This does not make them public.', to === 'archived' ? 'Archive' : 'Mark checked', to === 'archived')) return;
    const p = this.p, r = await this.act('/guide/lifecycle', whole ? { all: true, queue: p.queue || '', state: p.state || '', city: p.city || '', q: p.q || '', to } : { ids: this.picked, to }, 'Done');
    if (r) { this.toast(number(r.changed) + ' of ' + number(r.asked) + ' changed'); this.reload(); this.count(); }
  } }; }

// one directory record
function record() { return { ...feed(p => p.rec ? '/guide/hotels/' + p.rec : null), KINDS, edit: {}, pin: { precision: 'building' }, contact: { kind: 'phone' }, basis: '', invite: '', allow: '', big: null, place: null,
  async placeLink() { const r = await this.act('/guide/hotels/' + this.d.id + '/place-link', {}, 'Link ready'); if (r) this.place = { of: this.d.id, ...r }; },
  async copyPlace() { try { await navigator.clipboard.writeText(this.place.text); this.toast('Copied'); } catch (e) { this.toast('Press and hold the message to copy it', true); } },
  got(r) {
    this.edit = { name: r.name, state: r.state, city: r.city, lga: r.lga, address: r.address, property_type: r.property_type, keep: false };
    r.contacts.forEach(c => { c.how = c.note; c.note2 = ''; }); r.pins.forEach(x => { x.exact = x.precision === 'unknown' ? 'building' : x.precision; x.how = ''; });
  },
  async change(path, body, done) { if (await this.act('/guide' + path, body, done)) { await this.reload(); this.count(); } },
  async block(c) { if (await this.ask('Block ' + c.value + ' for every hotel?', 'For booking agencies and numbers that belong to nobody’s hotel.', 'Block', true)) await this.change('/block', { value: c.value, reason: c.how || 'Booking agency' }, 'Blocked'); },
  // What a person approved changes only on purpose, with the reason.
  async pinDecide(x, approve) {
    const placed = this.d.pins.some(y => y.status === 'approved'), correct = placed && (approve || x.status === 'approved');
    if (correct && !await this.ask(approve ? 'Change the approved position?' : 'Take this hotel off the map?', approve ? 'A person approved the one it has now. The new one takes its place at once, and your reason stays in the history.' : 'Guests no longer see where it is. Your reason stays in the history.', approve ? 'Change it' : 'Take it off', true)) return;
    await this.change('/pins/' + x.id, { approve, precision: x.exact, evidence: x.how, version: x.version, correct }, approve ? 'Approved' : 'Rejected');
  },
  keeps() { const f = (this.d.fixed || '').split(',').filter(Boolean); return f.length ? 'Set by a person, so imports leave these alone: ' + f.map(x => ({ lga: 'LGA', city: 'town', type: 'kind' })[x] || x).join(', ') + '.' : 'What you change here, imports leave alone.'; } }; }

// ---- photos ----
// The chosen photos are either ticked ones (kept while turning pages) or the
// whole list with its filters. The server says how many of them can be
// approved and why the others can't, so the button never guesses.
const photoList = p => ({ status: p.status || 'staged', state: p.state, city: p.city, category: p.kind, only: p.only, show: p.show, q: p.q, hotel: p.hotel, permission: p.permission, import: p.import });
function photoCentre() { let wait = null, ctl = null, beat = null; return { ...feed(p => p.view ? null : '/guide/photos?' + query({ ...photoList(p), page: p.page, size: 24 })), ...towns, KINDS, PHOTO_ONLY, HOW, BLOCKED, PJOB, PACT, STATUS, jobTime, counts: null, ready: null, space: null, places: null, placePage: 1, more: false, wantWhole: false, move: null, kind: '', big: null, opener: null, looking: 0, showStates: false,
  picked: [], whole: false, check: null, checking_: false, plan: null, form: null, job: null,
  async start() {
    this.townsOf(this.p.state); this.sums(); this.findJob(); this.allReady(); this.townSums(); this.api('GET', '/guide/photo-space').then(r => { this.space = r; }).catch(() => {});
    this.$watch('route', () => { this.townsOf(this.p.state); const now = JSON.stringify(photoList(this.p)); if (now !== this.was) { const state = this.p.state; if (JSON.parse(this.was).state !== state) this.townSums(1); this.was = now; this.clear(); if (this.wantWhole) { this.wantWhole = false; this.whole = true; } } });
    this.was = JSON.stringify(photoList(this.p));
    this.$watch('picked', () => this.weigh()); this.$watch('whole', () => this.weigh());
    beat = setInterval(() => { if (!document.hidden && this.tab === 'photos' && this.job && ['queued', 'running'].includes(this.job.status)) this.follow(); }, 1200);
  }, was: '',
  destroy() { clearInterval(beat); clearTimeout(wait); if (ctl) ctl.abort(); this.leaveFeed && this.leaveFeed(); },
  async sums() { try { this.counts = await this.api('GET', '/guide/photo-counts'); } catch (e) { /* only the numbers */ } },
  // how many photos of the whole country can be published now, and why others can't
  async allReady() { try { this.ready = await this.api('POST', '/guide/photo-check', { list: { status: 'staged' } }); } catch (e) { this.ready = null; } },
  async townSums(page = 1) { this.placePage = page; if (!this.p.state) { this.places = null; return; } const state = this.p.state; try { const r = await this.api('GET', '/guide/photo-places?' + query({ state, page, size: 10 })); if (this.p.state === state) this.places = r; } catch (e) { this.places = null; } },
  townNums() { const d = this.places || {}; return { page: d.page || 1, total: d.total || 0, size: d.size || 10, go: n => this.townSums(n) }; },
  // the one reason the big button is off, or ''
  whyNotAll() {
    if (!this.can('all')) return 'Only a super administrator publishes the whole country at once. You can publish a hotel, a town or a state below.';
    if (!this.ready) return 'Counting what can be published…';
    if (this.job && ['queued', 'running'].includes(this.job.status)) return 'Job ' + this.job.id + ' is running. Wait until it has finished, or pause it.';
    if (!this.ready.chosen) return 'Every photo has been decided. Nothing is waiting.';
    if (!this.ready.eligible) { const b = this.blockedList(this.ready)[0]; return b[0] === 'permission' ? 'No permission is written down for ' + (b[1] === 1 ? 'this photo' : 'these ' + number(b[1]) + ' photos') + ' yet. One document can cover a whole import.' : 'None can be published: ' + BLOCKED[b[0]].toLowerCase() + '.'; }
    return '';
  },
  publishAll() { this.opener = document.activeElement; const r = this.ready; this.plan = { action: 'approve', n: r.eligible, check: r, words: 'Every photo in Nigeria that can be published', body: { list: { status: 'staged', only: 'ready' } } }; },
  says() { return (this.counts && this.counts.says || []).map(x => (x.says ? '“' + x.says + '”' : 'nothing') + ' (' + number(x.n) + ')').join(', '); },
  wholeImport() { this.newPermission(); this.form.scope = 'import'; },
  // ---- choosing ----
  choices() { const p = this.p, l = [['page', 'This page'], ['list', 'Everything in this list' + (this.d ? ' (' + number(this.d.total) + ')' : '')]]; if (p.city) l.push(['town', 'All of ' + p.city]); if (p.state) l.push(['state', 'All of ' + p.state]); l.push(['ready', 'All that can be published' + (p.state ? ' in ' + p.state : ' in Nigeria')]); return l; },
  choose_(v) {
    if (v === 'page') return this.tickPage(true);
    if (v === 'list') { this.picked = []; this.whole = true; return; }
    const keep = v === 'ready' ? { state: this.p.state, city: '', only: 'ready', status: '' } : { state: this.p.state, city: v === 'town' ? this.p.city : '', only: '', status: this.p.status }, to = { q: '', kind: '', show: '', hotel: '', permission: '', import: '', ...keep };
    const same = query(photoList({ ...this.p, ...to })) === query(photoList(this.p)); if (same) { this.picked = []; this.whole = true; } else { this.wantWhole = true; this.set(to); }
  },
  clear() { this.picked = []; this.whole = false; this.check = null; },
  pageAll() { const l = this.d ? this.d.photos : []; return l.length > 0 && l.every(x => this.picked.includes(x.id)); },
  tickPage(on) { const ids = this.d.photos.map(x => x.id); this.whole = false; this.picked = on ? [...new Set([...this.picked, ...ids])] : this.picked.filter(i => !ids.includes(i)); },
  tickHotel(x) { if (String(this.p.hotel || '') !== String(x.hotel_id)) { this.wantWhole = true; this.set({ hotel: x.hotel_id }); } else this.whole = true; },
  on(x) { return this.whole || this.picked.includes(x.id); },
  number_() { return this.whole ? (this.d ? this.d.total : 0) : this.picked.length; },
  choice() { return this.whole ? { list: photoList(this.p) } : { ids: this.picked }; },
  weigh() {
    clearTimeout(wait); if (ctl) ctl.abort(); this.check = null; if (!this.number_()) { this.checking_ = false; return; }
    this.checking_ = true;
    wait = setTimeout(async () => { const my = ctl = new AbortController(); try { const r = await this.api('POST', '/guide/photo-check', this.choice(), { signal: my.signal }); if (ctl === my) this.check = r; } catch (e) { if (e.name !== 'AbortError') this.toast(e.message, true); } finally { if (ctl === my) this.checking_ = false; } }, 150);
  },
  blockedList(c) { return Object.entries(c ? c.blocked : {}).sort((a, b) => b[1] - a[1]); },
  blockedSum(c) { return this.blockedList(c).reduce((n, x) => n + x[1], 0); },
  // the one reason Approve is off, or '' when it is on
  whyNot() {
    if (!this.number_()) return 'Choose photos first: tick them, or take the whole list.';
    if (this.checking_ || !this.check) return 'Checking the permission of the photos you chose…';
    if (!this.check.eligible) { const b = this.blockedList(this.check)[0]; return b && b[0] === 'permission' ? 'No permission is written down for these photos. Press “Add permission” first.' : 'None of these can be published: ' + (b ? BLOCKED[b[0]].toLowerCase() : 'nothing is chosen') + '.'; }
    if (this.job && ['queued', 'running'].includes(this.job.status)) return 'Wait until the job that is running now has finished.';
    return '';
  },
  words() { const p = this.p; if (!this.whole) return plural(this.picked.length, 'ticked photo'); return 'Whole list: ' + [{ staged: 'waiting', approved: 'published', rejected: 'rejected' }[p.status || 'staged'], p.only && PHOTO_ONLY[p.only].toLowerCase(), KINDS[p.kind], p.hotel && 'one hotel', p.city, p.state, p.show && { public: 'public hotels', hidden: 'hotels not public' }[p.show], p.q && '“' + p.q + '”', p.permission && 'permission ' + p.permission, p.import && 'import ' + p.import].filter(Boolean).join(', '); },
  // ---- deciding ----
  planIt(action, x) { this.opener = document.activeElement; this.plan = { action, one: x, n: x ? 1 : this.number_(), check: x ? { chosen: 1, eligible: 1, blocked: {}, hotels: 1, public: x.public ? 1 : 0, records: [] } : this.check, words: x ? 'Photo ' + x.id + ' of ' + x.hotel : this.words(), body: x ? { ids: [x.id] } : this.choice() }; },
  unplan() { this.plan = null; backTo(this.opener); },
  async go_() {
    const a = this.plan, r = await this.act('/guide/photo-jobs', { ...a.body, action: a.action, expect: a.action === 'approve' ? a.check.eligible : a.n, what: a.words }, 'Started');
    if (!r) { this.weigh(); return; }
    this.plan = null; this.big = null; this.clear(); this.took(r.job);
  },
  took(j) { this.job = j; this.tell(j); this.reload(); this.sums(); this.count(); this.allReady(); this.townSums(this.placePage); },
  tell(j) { if (j.status === 'done') this.toast(plural(j.ok, 'photo') + ' ' + PACT[j.action][2] + (j.skipped ? ', ' + number(j.skipped) + ' left out' : '') + (j.failed ? ', ' + number(j.failed) + ' failed' : ''), j.failed > 0); else if (j.status === 'failed') this.toast('The job stopped: ' + j.note, true); },
  async undo(j) { if (!await this.ask('Undo job ' + j.id + '?', number(j.ok) + ' photos go back to what they were before. Photos somebody decided about again since stay as they are.', 'Undo it', j.action === 'approve')) return; const r = await this.act('/guide/photo-jobs/' + j.id + '/undo', {}, 'Started'); if (r) this.took(r.job); },
  // ---- mending ----
  async keepHere(x) { if (await this.ask('Is this really ' + x.hotel + '?', 'The same picture at ' + plural(x.shared, 'other hotel') + ' is rejected. No file is deleted.', 'Yes, it is this hotel')) { const r = await this.act('/guide/images/' + x.id + '/keep', {}, 'Settled'); if (r) { this.close_(); this.reload(); this.sums(); this.allReady(); } } },
  moving(ids, from) { this.opener = document.activeElement; this.move = { ids, from, word: '', found: [], to: null }; },
  seekHotel(v) { clearTimeout(wait); this.move.to = null; wait = setTimeout(async () => { if (!this.move || v.trim().length < 2) return; try { this.move.found = (await this.api('GET', '/guide/hotels?' + query({ q: v.trim(), page: 1, size: 8 }))).hotels; } catch (e) { this.toast(e.message, true); } }, 300); },
  async moveIt() { const m = this.move, r = await this.act('/guide/photo-move', { ids: m.ids, to: m.to.id }, 'Moved'); if (r) { this.toast(r.moved === m.ids.length ? plural(r.moved, 'photo') + ' moved. They wait there to be published' : plural(r.moved, 'photo') + ' moved. The hotel had the others already'); this.move = null; this.big = null; this.clear(); this.reload(); this.sums(); this.allReady(); } },
  async findJob() { try { const r = await this.api('GET', '/guide/photo-jobs'); this.job = r.rows.find(j => ['queued', 'running'].includes(j.status)) || null; } catch (e) { /* only the bar */ } },
  async follow() { try { const r = await this.api('GET', '/guide/photo-jobs/' + this.job.id); if (!this.job || this.job.id !== r.job.id) return; this.job = r.job; if (!['queued', 'running'].includes(r.job.status)) { this.tell(r.job); kept.clear(); this.reload(); this.weigh(); this.count(); this.allReady(); this.townSums(this.placePage); } this.sums(); } catch (e) { /* asked again soon */ } },
  done(j) { return j.ok + j.skipped + j.failed; }, pct(j) { return j.total ? Math.floor(this.done(j) * 100 / j.total) : 0; },
  async jobDo(j, what) { if (await this.act('/guide/photo-jobs/' + j.id + '/' + what, {}, what === 'stop' ? 'It pauses after the photos in hand' : 'It goes on')) { this.job = { ...j, status: 'queued' }; this.follow(); } },
  // ---- permission ----
  newPermission(x) {
    this.opener = document.activeElement; const l = this.d ? this.d.photos : [], chosen = x ? [x] : l.filter(y => this.picked.includes(y.id)), hotels = [...new Map(chosen.map(y => [y.hotel_id, y.hotel])).entries()];
    const one = this.p.hotel && l.length ? [[l[0].hotel_id, l[0].hotel]] : hotels;
    this.form = { scope: one.length ? 'hotels' : 'photos', hotels: one, photos: x ? [x.id] : [...this.picked], import: this.p.import || '', giver: '', how: '', given_on: '', details: '', seen: false, err: '', jobs: [] };
    if (this.can('all')) this.api('GET', '/guide/list/imports?size=50').then(r => { if (this.form) this.form.jobs = r.rows.filter(i => i.kind === 'images' && !i.dry); }).catch(() => {});
  },
  addHotel(h) { if (!this.form.hotels.some(x => x[0] === h.id)) this.form.hotels.push([h.id, h.name]); this.form.found = []; this.form.word = ''; },
  findHotel(v) { clearTimeout(wait); wait = setTimeout(async () => { if (v.trim().length < 2) { this.form.found = []; return; } try { this.form.found = (await this.api('GET', '/guide/hotels?' + query({ q: v.trim(), page: 1, size: 8 }))).hotels; } catch (e) { this.toast(e.message, true); } }, 300); },
  unform() { this.form = null; backTo(this.opener); },
  async putPermission() {
    const f = this.form, b = new FormData(); if (this.busy) return; f.err = '';
    for (const k of ['scope', 'giver', 'how', 'given_on', 'details', 'import']) b.append(k, f[k]);
    b.append('hotels', JSON.stringify(f.hotels.map(h => h[0]))); b.append('photos', JSON.stringify(f.photos)); b.append('seen', f.seen ? 'yes' : '');
    const file = this.$refs.paper && this.$refs.paper.files[0]; if (file) b.append('document', file);
    this.busy = true;
    try { const r = await this.api('POST', '/guide/permissions' + (f.scope === 'import' ? '/import' : ''), b); kept.clear(); this.form = null; this.big = null; this.toast('Permission kept. It covers ' + plural(r.photos, 'photo') + ' that had none'); this.reload(); this.sums(); this.allReady(); this.weigh(); }
    catch (e) { f.err = e.message; } finally { this.busy = false; }
  },
  // ---- one photo ----
  async sort(kind) { if (this.picked.length && kind && await this.act('/guide/photo-category', { ids: this.picked.slice(0, 100), category: kind }, 'Sorted')) { this.reload(); this.sums(); } this.kind = ''; },
  async main(x) { if (await this.act('/guide/images/' + x.id + '/main', {}, 'Main photo of ' + x.hotel)) { this.close_(); this.reload(); } },
  see(x) { this.opener = document.activeElement; this.big = x; }, close_() { this.big = null; backTo(this.opener); },
  step(n) { const l = this.d.photos, i = l.findIndex(x => x.id === this.big.id) + n; if (l[i]) this.big = l[i]; },
  // Looks for files that went missing, 2,000 photos at a time.
  async files() {
    let after = 0, looked = 0, broken = 0;
    try { do { const r = await this.api('POST', '/guide/photo-files', { after }); after = r.next; looked += r.looked; broken += r.broken; this.looking = looked; } while (after); this.toast(number(looked) + ' photos looked at, ' + number(broken) + ' files missing'); this.sums(); }
    catch (e) { this.toast(e.message, true); } finally { this.looking = 0; }
  } }; }
function permissionList() { return { ...feed(p => '/guide/permissions?' + query({ q: p.q, ended: p.ended, page: p.page })), HOW, why: '', end_: 0,
  covers(x) { return x.scope === 'import' ? 'Every photo of import ' + x.import_id : x.scope === 'photos' ? 'Chosen photos' : x.names + (x.hotels > 3 ? ' and ' + (x.hotels - 3) + ' more' : ''); },
  async end(x) { if (await this.ask('End this permission?', plural(x.approved, 'photo') + ' approved with it leave the public site at once, unless another permission covers them. Nothing is deleted.', 'End it', true)) { const r = await this.act('/guide/permissions/' + x.id + '/end', { why: this.why }, 'Ended'); if (r) { this.toast(plural(r.hidden, 'photo') + ' hidden'); this.end_ = 0; this.why = ''; this.reload(); this.count(); } } } }; }
function photoJobs() { return { ...feed(p => '/guide/photo-jobs?' + query({ page: p.page }), { every: 2500, when: s => s.d && s.d.rows.some(j => ['queued', 'running'].includes(j.status)) }), PJOB, PACT, left: null,
  async undo(j) { if (await this.ask('Undo job ' + j.id + '?', number(j.ok) + ' photos go back to what they were before. Photos somebody decided about again since stay as they are.', 'Undo it', j.action === 'approve') && await this.act('/guide/photo-jobs/' + j.id + '/undo', {}, 'Started')) this.reload(); },
  done(j) { return j.ok + j.skipped + j.failed; }, pct(j) { return j.total ? Math.floor(this.done(j) * 100 / j.total) : 0; },
  async out(j, page = 1) { try { this.left = await this.api('GET', '/guide/photo-jobs/' + j.id + '?page=' + page); } catch (e) { this.toast(e.message, true); } },
  leftNums() { const l = this.left; return { page: l.page, total: l.total, size: l.size, go: n => this.out(l.job, n) }; },
  async go_(j, what) { if (await this.act('/guide/photo-jobs/' + j.id + '/' + what, {}, what === 'stop' ? 'It pauses after the photos in hand' : 'It goes on')) this.reload(); } }; }

// ---- imports ----
// job puts an import into words and numbers. A trial run saves nothing, so its
// place in the file is kept apart (tried).
function job(i) {
  const trial = !!i.dry, at = trial && i.status !== 'done' ? i.tried : Math.max(i.position, trial ? i.tried : 0), total = i.total || 0;
  const pct = total ? Math.min(100, at * 100 / total) : i.status === 'done' ? 100 : null;
  const beat = i.beat_at ? (Date.now() - new Date(i.beat_at)) / 1000 : null, ran = i.run_at && i.beat_at ? (new Date(i.beat_at) - new Date(i.run_at)) / 1000 : 0;
  const speed = i.status === 'running' && ran > 5 && at > i.run_from ? (at - i.run_from) / ran : 0, left = total ? Math.max(0, total - at) : null;
  return { trial, at, total, pct, left, speed, name: IMPORT_KIND[i.kind] + ' import #' + i.id, quiet: i.status === 'running' && beat !== null && beat > 180,
    ends: speed && left ? fmtTime(new Date(Date.now() + left / speed * 1000).toISOString()) : '', chip: i.stop_by && i.status === 'running' ? ['Stopping', 'warn'] : JOB[i.status] || [label(i.status), ''] };
}
function importCentre() { return { ...feed(p => '/guide/list/imports?' + query({ page: p.page, size: 15 }), { every: 12000, when: s => !!s.now_() }), job, files_: [], ask_: { kind: 'hotels', file: '', dry: true }, see_: null, bad: null, opener: null,
  async start() { try { const r = await this.api('GET', '/guide/imports'); this.files_ = r.files; } catch (e) { this.toast(e.message, true); } },
  now_() { return this.d && this.d.rows.find(i => i.status === 'running' || i.status === 'queued'); },
  head() { return this.d && (this.now_() || this.d.rows[0]); },
  async begin() {
    const a = this.ask_; if (!a.dry && !await this.ask('Import ' + a.file + ' for real?', 'New records wait for a check before anyone can see them. Photos stay private. You can undo the import.', 'Start')) return;
    if (await this.act('/guide/imports', a, 'Waiting to start. It runs on its own')) this.reload();
  },
  async stop_(i) { if (await this.ask('Stop this import?', 'It stops after the records it is saving now. What is saved stays, and it can go on later from there.', 'Stop', true) && await this.act('/guide/imports/' + i.id + '/stop', {}, 'It stops at the next safe point')) this.reload(); },
  async on_(i) { if (await this.act('/guide/imports/' + i.id + '/resume', {}, 'It goes on from where it stopped')) this.reload(); },
  async undo(i) {
    if (!await this.ask('Undo the import of ' + i.file + '?', { hotels: 'Every hotel it brought in is archived and leaves the public site. Hotels that joined or are being claimed stay. Details it changed on older hotels are kept.', images: 'Every photo it brought in is taken off the public site.', contacts: 'Contacts nobody has approved yet are rejected. Approved ones stay.' }[i.kind] + ' Nothing is deleted: importing the file again brings it back.', 'Undo', true)) return;
    const r = await this.act('/guide/imports/' + i.id + '/undo', {}, 'Undone'); if (r) { this.toast(number(r.changed) + ' taken back'); this.reload(); this.count(); }
  },
  async problems(i, page = 1) { try { this.bad = { id: i.id, ...await this.api('GET', '/guide/list/problems?' + query({ is: i.id, page, size: 15 })) }; } catch (e) { this.toast(e.message, true); } },
  badNums() { const b = this.bad; return { page: b.page, total: b.total, size: b.size, go: n => this.problems(b, n) }; } }; }

// ---- review queue ----
const REVIEW = [['', 'What is waiting'], ['reports', 'Reports'], ['doubles', 'Possible doubles'], ['claims', 'Ownership claims'], ['invites', 'Invitations'], ['history', 'History']];
function review() { return { ...feed(p => ({ '': '/guide/overview', undefined: '/guide/overview', reports: '/guide/list/' + (p.done ? 'answered' : 'reports') + '?', doubles: '/guide/list/doubles?' + query({ is: p.state }), claims: '/guide/list/claims?' + query({ is: p.is || 'pending' }), invites: '/guide/list/invites?', history: '/guide/list/history?' })[p.view] + (p.view ? '&' + query({ page: p.page, size: p.view === 'history' ? 25 : 10 }) : '')), REVIEW, WHY, held: [],
  got(d) { (d.rows || []).forEach(r => Object.assign(r, { say: '', doc: '', call: '', code: '', join: '' })); if (this.p.view === 'claims') this.holds(); },
  tabs_() { return REVIEW.filter(t => this.can('all') || !['claims', 'invites'].includes(t[0])); },
  async holds() { try { this.held = (await this.api('GET', '/guide/held')).map(h => ({ ...h, note: '', code: '' })); } catch (e) { this.toast(e.message, true); } },
  async change(path, body, done) { if (await this.act('/guide' + path, body, done)) { this.reload(); this.count(); } },
  async settle(r, how) { if (how === 'hide' && !await this.ask('Take ' + r.hotel + ' off the public site?', 'You can make it public again later.', 'Take it off', true)) return; await this.change('/reports/' + r.id, { fixed: how === 'fixed', hide: how === 'hide', answer: r.say }); },
  async decide(c, action) {
    const t = { approve: ['Make ' + c.name + ' the owner?', 'Of ' + c.hotel + '. A code proves who holds the phone, not who owns the hotel: approve only after you saw a document and called the hotel.', 'Approve owner'], reject: ['Reject this claim?', 'The claimant sees your reason.', 'Reject', true], suspend: ['Suspend this owner?', 'Online booking for ' + c.hotel + ' stops at once.', 'Suspend', true], restore: ['Give the hotel back?', c.name + ' is the owner of ' + c.hotel + ' again.', 'Give back'], link: ['Join to registered hotel ' + c.join + '?', 'The directory record and that hotel become one.', 'Join'] }[action];
    if (await this.ask(...t)) await this.change('/claims/' + c.id, { action, code: c.code, evidence: c.doc, callback: c.call, reason: c.say, tenant: c.join });
  },
  paper(f) { return this.save('/guide/evidence/' + f.id, f.name); },
  async send(i) { if (await this.ask('Send this paid SMS to ' + i.phone + '?', i.text, 'Send')) await this.change('/invites/' + i.id + '/send', { confirm: 'send' }, 'Sent'); } }; }

// ---- publishing ----
function publishing() { return { ...feed(p => '/guide/publishing?' + query({ group: p.group || 'eligible', state: p.state, page: p.page || 1 })), ...ticks('hotels'), basis: '', farWhy: '', refused: [],
  nums() { const d = this.d || {}; return { page: d.page || 1, size: d.size || 50, total: d[this.p.group || 'eligible'] || 0, go: n => this.set({ page: n }) }; },
  async out(r) { if (!r) return; this.refused = r.refused || []; this.toast(number(r.changed) + ' public now' + (this.refused.length ? ', ' + number(this.refused.length) + ' were not: see why' : '') + (r.left ? ', ' + number(r.left) + ' left' : '')); this.reload(); this.count(); },
  async publish() { if (await this.ask('Show ' + plural(this.picked.length, 'hotel') + ' to the public?', 'As directory only: nobody can book them. Your reason is kept: “' + this.basis + '”', 'Make public')) this.out(await this.act('/guide/lifecycle', { ids: this.picked, to: 'published', basis: this.basis }, 'Done')); },
  async next() { const n = Math.min(this.d.most, this.d.eligible); if (await this.ask('Show ' + plural(n, 'hotel') + (this.p.state ? ' in ' + this.p.state : '') + ' to the public?', 'As directory only: nobody can book them. Your reason is kept: “' + this.basis + '”', 'Make public')) this.out(await this.act('/guide/publish-next', { state: this.p.state || '', basis: this.basis }, 'Done')); },
  async far() { const n = Math.min(this.d.most, this.d.far); if (!await this.ask('Say that ' + plural(n, 'pair') + ' are different hotels?', 'Like names, in different towns and on different streets.', 'They are different')) return; const r = await this.act('/guide/duplicates/far', { basis: this.farWhy }, 'Done'); if (r) { this.toast(number(r.changed) + ' pairs settled' + (r.left ? ', ' + number(r.left) + ' left' : '')); this.reload(); this.count(); } } }; }

// ---- follow-up of listed hotels ----
function followUp() { return { ...feed(p => '/guide/leads?' + query({ stage: p.stage, state: p.state, q: p.q, who: p.mine && this_me(), due: p.due, page: p.page })), STAGES, one: null, notes: [], f: {}, opener: null,
  async see(h) { this.opener = document.activeElement; this.one = h; this.f = { said: '', who: h.who || this.me.email, due: h.due, note: '' }; this.notes = []; try { this.notes = await this.api('GET', '/guide/leads/' + h.id); } catch (e) { this.toast(e.message, true); } },
  shut() { this.one = null; backTo(this.opener); },
  async put() { if (await this.act('/guide/leads/' + this.one.id, this.f, 'Saved')) { this.shut(); this.reload(); } } }; }
const this_me = () => Alpine.$data(document.body).me.email;

// ---- places ----
function places() { return { ...feed((p, s) => s.can('guide') ? '/guide/places?' + query({ state: p.state, by: p.by, q: p.q, page: p.page, size: 25 }) : '/areas?' + query({ q: p.q, page: p.page, towns: p.by === 'city' ? 1 : '', size: 25 })) }; }

// ---- visitors ----
function visitors() { return { ...feed(p => '/guide/visits?days=' + (p.days || 30)), top: [], skip: 0,
  start() { this.ranking(); this.$watch('route', () => { if (this.tab === 'visits') this.ranking(); }); },
  asked() { return query({ days: this.p.days || 30, sort: this.p.rank || 'opened', state: this.p.state }); },
  async ranking(skip = 0) { try { this.top = await this.api('GET', '/guide/visits/hotels?' + this.asked() + '&skip=' + skip); this.skip = skip; } catch (e) { this.toast(e.message, true); } },
  versus(k) { const a = this.d.now[k] || 0, b = this.d.before[k] || 0; if (!b) return a ? 'None in the period before' : 'None yet'; const n = Math.round((a - b) * 100 / b); return n === 0 ? 'Same as the period before' : Math.abs(n) + '% ' + (n > 0 ? 'more' : 'fewer') + ' than before'; },
  share(n, list) { const all = list.reduce((x, r) => x + r.n, 0); return all ? Math.round(n * 100 / all) + '%' : ''; },
  tall(list, key = 'n') { return Math.max(1, ...list.map(r => r[key])); },
  // Every day of the period, with 0 where nobody came.
  daysAll() { const have = Object.fromEntries(this.d.days.map(d => [d.day, d])), out = []; for (let d = new Date(this.d.from + 'T12:00:00Z'), end = new Date(this.d.to + 'T12:00:00Z'); d <= end; d.setUTCDate(d.getUTCDate() + 1)) { const k = d.toISOString().slice(0, 10); out.push(have[k] || { day: k, visitors: 0, pages: 0 }); } return out; },
  hours() { const have = Object.fromEntries(this.d.hour.map(h => [+h.name, h.n])); return Array.from({ length: 24 }, (_, h) => ({ h, n: have[h] || 0 })); },
  busiest() { const t = [...this.hours()].sort((a, b) => b.n - a.n)[0]; return t.n ? 'Busiest: ' + t.h + ':00 to ' + (t.h + 1) % 24 + ':00' : 'No visits yet'; },
  steps() { const n = this.d.now; return [['Visited the site', n.visitor || 0], ['Searched', n.Searched || 0], ['Opened a hotel', n['Opened a hotel'] || 0], ['Tapped Call', n['Tapped Call'] || 0], ['Tapped Directions', n['Tapped Directions'] || 0], ['Used my location', n['Used my location'] || 0], ['Started a claim', n['Started a claim'] || 0]]; },
  groups() { const d = this.d; return [['search', 'What people search for', 'No searches yet.', d.search], ['missed', 'Searched for, not found', 'Every search found something.', d.missed], ['state', 'States people look at', 'Nothing yet.', d.state], ['page', 'Pages people open', 'Nothing yet.', d.page], ['source', 'Where visitors came from', 'Nothing yet.', d.source], ['device', 'Phone or computer', 'Nothing yet.', d.device]]; } }; }
