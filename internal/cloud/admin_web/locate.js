// Positions from our own map, in the hotel checker (T111). A run only
// proposes; a person approves each position.
const PCLASS = { owner: ['Sent by the hotel', 'good'], high: ['High-confidence hotel match', 'good'], street: ['Approximate: the street', 'blue'], area: ['Approximate: the area', 'warn'], weak: ['Needs a closer look', 'warn'], conflict: ['Conflicting evidence', 'bad'] };
const RUN = { waiting: 'In line', working: 'Working', paused: 'Paused', done: 'Finished, not applied', applied: 'Applied', undone: 'Taken back' };

function locator() { let beat = null; return { ...feed(() => '/guide/locate'), PCLASS, RUN, f: { pilot: true, state: '', limit: '', workers: 2 }, tried: null,
  start() { beat = setInterval(() => { const r = this.last(); if (!document.hidden && this.tab === 'checker' && this.p.view === 'positions' && r && ['waiting', 'working'].includes(r.status)) this.load(true); }, 5000); },
  destroy() { clearInterval(beat); this.leaveFeed(); },
  last() { return this.d && this.d.runs && this.d.runs[0]; },
  open() { const r = this.last(); return !!r && ['waiting', 'working', 'paused'].includes(r.status); },
  waiting() { return (this.d || {}).waiting_hotels || 0; }, // hotels: one can wait in several classes
  pct(n, all) { return all ? Math.round(n * 1000 / all) / 10 + '%' : '0%'; },
  async begin() {
    const what = this.f.pilot ? 'the pilot: 50 hotels each from Delta, FCT, Lagos and Rivers' : (this.f.state ? 'hotels in ' + this.f.state : 'every hotel without a position') + (Number(this.f.limit) ? ', at most ' + number(this.f.limit) : '');
    if (!await this.ask('Look for ' + what + '?', 'Only our own map is read, so it costs nothing. Nothing changes until you apply the run.', 'Start')) return;
    const r = await this.act('/guide/locate/start', { pilot: this.f.pilot, state: this.f.pilot ? '' : this.f.state, limit: Number(this.f.limit) || 0, workers: Number(this.f.workers) || 2 }, 'Started');
    if (r) { this.toast(plural(r.hotels, 'hotel') + ' in line'); this.reload(); }
  },
  async pause(on) { if (await this.act('/guide/locate/pause', { pause: on }, on ? 'Paused' : 'Going on')) this.reload(); },
  async stop() { if (await this.ask('Stop this run?', 'What was found so far stays and can be applied. Hotels not reached yet are left out.', 'Stop', true) && await this.act('/guide/locate/stop', {}, 'Stopped')) this.reload(); },
  async trial(r) { this.busy = true; try { this.tried = await this.api('POST', '/guide/locate/' + r.id + '/trial', {}); } catch (e) { this.toast(e.message, true); } finally { this.busy = false; } },
  async apply(r) { if (await this.ask('Apply run ' + r.id + '?', 'A copy of the directory is made first. Each result then waits for a person as a proposed position. Nothing is approved and no record changes.', 'Apply') && await this.act('/guide/locate/' + r.id + '/apply', {}, 'Applied')) { this.tried = null; this.reload(); } },
  async undo(r) {
    if (!await this.ask('Take run ' + r.id + ' back?', 'Its proposed positions that nobody has decided yet are removed. Those a person approved or rejected stay.', 'Take back', true)) return;
    const x = await this.act('/guide/locate/' + r.id + '/undo', {}, 'Taken back'); if (x) { this.toast(plural(x.removed, 'position') + ' removed, ' + number(x.kept) + ' decided by a person kept'); this.reload(); }
  } }; }

function locateReview() { return { ...feed(p => '/guide/locate/candidates?' + query({ class: p.class || 'high', state: p.state, page: p.page, size: 20 }), { main: false }), PCLASS, picked: [], how: '',
  got(d) { this.picked = this.picked.filter(id => d.rows.some(x => x.id === id)); d.rows.forEach(x => { x.exact = ''; }); }, // only what is on the screen can be decided
  all() { const ids = (this.d ? this.d.rows : []).filter(x => ['owner', 'high', 'street', 'weak'].includes(x.class)).map(x => x.id); this.picked = this.picked.length === ids.length ? [] : ids; },
  link(x) { const a = x.lat_e6 / 1e6, b = x.lng_e6 / 1e6; return 'https://www.openstreetmap.org/?mlat=' + a + '&mlon=' + b + '#map=18/' + a + '/' + b; },
  async decide(approve) {
    if (approve && !await this.ask('Approve ' + plural(this.picked.length, 'position') + '?', 'Each becomes the hotel’s place on the public map. Only approve what you have looked at.', 'Approve')) return;
    const pins = (this.d ? this.d.rows : []).filter(x => this.picked.includes(x.id)).map(x => ({ id: x.id, version: x.version, exact: approve ? x.exact || '' : '' }));
    const r = await this.act('/guide/locate/decide', { pins, approve, evidence: this.how }, 'Checked');
    if (r) { if (r.problems.length) this.toast(plural(r.problems.length, 'position') + ' not changed: ' + r.problems.slice(0, 2).join(' · '), true); else this.toast(plural(r.done, 'position') + (approve ? ' approved' : ' rejected')); this.picked = []; this.reload(); }
  } }; }

// Where every hotel stands, each counted once (T148).
const OUTCOME = { building: 'Building approved', street: 'Street approved', review: 'Waiting for a person', address: 'No street address', none: 'Nothing proposed', audit: 'Needs an audit' };

function coverage() { return { ...feed(p => '/guide/coverage?' + query({ scope: p.scope }), { main: false }), OUTCOME,
  total() { return this.d ? [{ state: 'Nigeria', all: true, ...this.d.all }, ...this.d.states] : []; },
  part(n, all) { return all ? Math.round(n * 1000 / all) / 10 + '%' : '0%'; } }; }

function coverageHotels() { return { ...feed(p => p.outcome ? '/guide/coverage/hotels?' + query({ scope: p.scope, outcome: p.outcome, state: p.in, page: p.cpage }) : null, { main: false }), OUTCOME,
  steps() { const d = this.d || {}; return { page: d.page || 1, total: d.total || 0, size: d.size || 20, go: n => this.set({ cpage: n }) }; } }; }

// The audit of exact positions (T220). An open audit shows how much is
// done, never how it goes. "99%" is written only when the server says so.
const WRONGS = { near: 'Close by, not at the pin', street: 'Only the right street', place: 'Another part of town, town or state', other: 'Another hotel or branch', gone: 'Closed, moved or renamed' };
const AUDITS = { open: ['Open', 'blue'], finished: ['Finished', 'good'], given_up: ['Given up', 'warn'] };
const outOf = (n, all) => all ? (Math.floor(n * 10000 / all) / 100) + '%' : '0%'; // rounded down: 98.996% is not 99%

function mapAudits() { return { ...feed(() => '/guide/map-audits', { rows: false }), WRONGS, AUDITS, outOf, f: { size: 299, purpose: '', left_out: '', again: false }, end: '', faults: {},
  now() { return this.d && this.d.rows.find(x => x.status === 'open'); },
  day(t) { return t ? new Date(t).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' }) : ''; },
  low(x) { return (Math.floor(x * 10000) / 100).toFixed(2) + '%'; },
  async draw() {
    if (!await this.ask('Draw ' + plural(Number(this.f.size), 'position') + '?', 'The server picks them by chance and writes the list down. It can’t be changed or drawn again quietly: one that is given up stays here with the reason.', 'Draw')) return;
    if (await this.act('/guide/map-audits', { ...this.f, size: Number(this.f.size) }, 'Drawn. People can start to look')) { this.f.purpose = ''; this.reload(); }
  },
  async finish(x) {
    const left = x.size - x.decided;
    if (!await this.ask('Finish this audit?', left ? plural(left, 'position') + ' not decided yet will count as not right.' : 'The result is worked out and kept as it is.', 'Finish', left > 0)) return;
    if (await this.act('/guide/map-audits/' + x.id + '/finish', { statement: this.end, early: left > 0 }, 'Finished')) { this.end = ''; this.reload(); }
  },
  async drop(x) { if (await this.ask('Give this audit up?', 'It has no result, stays in the list with your reason, and no claim can be made until another one is finished.', 'Give up', true) && await this.act('/guide/map-audits/' + x.id + '/give-up', { why: this.end }, 'Given up')) { this.end = ''; this.reload(); } },
  async wrong(x) { if (this.faults[x.id]) { delete this.faults[x.id]; return; } try { this.faults[x.id] = (await this.api('GET', '/guide/map-audits/' + x.id + '/faults')).rows; } catch (e) { this.toast(e.message, true); } },
  spot(x) { return 'https://www.openstreetmap.org/?mlat=' + x.lat_e6 / 1e6 + '&mlon=' + x.lng_e6 / 1e6 + '#map=18/' + x.lat_e6 / 1e6 + '/' + x.lng_e6 / 1e6; } }; }

const DOUBT = { place: 'Place', rough: 'Not exact', disputed: 'Disputed', reported: 'Guest', address: 'Address', spot: 'Same spot' };
function doubts() { return { ...feed(p => '/guide/doubts?' + query({ page: p.dpage }), { main: false }), DOUBT,
  steps() { const d = this.d || {}; return { page: d.page || 1, total: d.total || 0, size: d.size || 20, go: n => this.set({ dpage: n }) }; } }; }

// What the directory really knows, and the lists of work behind it (T233).
// A share is rounded down and always beside what it is a part of.
function truth() { return { ...feed(p => '/guide/truth?' + query({ state: p.state, by: p.by }), { main: true, rows: false }),
  got(d) { d.kinds.forEach(k => { WORK[k.key] = k.name; }); },
  part(n, all) { return all ? Math.floor(n * 100 / all) + '%' : '–'; },
  of(n, all) { return number(n) + ' of ' + number(all) + ' (' + this.part(n, all) + ')'; },
  place(n) { return n === 'FCT' ? 'Abuja (FCT)' : n; },
  booked() { const b = this.d ? this.d.book : {}; return this.p.state ? b[this.p.state] || 0 : Object.values(b).reduce((a, n) => a + n, 0); },
  open(k, town) { this.set({ kind: k, town: town || '', wpage: '' }); this.$nextTick(() => { const el = document.getElementById('work'); if (el) el.scrollIntoView({ block: 'start' }); }); } }; }
const WORK = {};
function work() { return { ...feed(p => p.kind ? '/guide/truth/work?' + query({ kind: p.kind, state: p.state, town: p.town, page: p.wpage }) : null, { main: false }),
  title() { return WORK[this.p.kind] || ''; },
  file() { this.save('/guide/truth/file?' + query({ kind: this.p.kind, state: this.p.state, town: this.p.town }), 'hotels-to-check.csv'); },
  steps() { const d = this.d || {}; return { page: d.page || 1, total: d.total || 0, size: d.size || 20, go: n => this.set({ wpage: n }) }; } }; }
