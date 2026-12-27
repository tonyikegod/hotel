// Tools for running the platform (T90): data quality, the hotel checker,
// notes, notices, income ahead, setup progress, the team and what we hold.
Object.assign(QUEUES, { weak: 'Little is known (under 40)', middling: 'Half complete (40 to 69)', good: 'Well filled in (70 or more)', no_phone: 'No approved phone', no_pin: 'No approved map pin', no_cover: 'No approved photo', no_town: 'Town not known', no_lga: 'LGA not known', no_facilities: 'No facilities', no_rooms: 'No rooms listed', old: 'Not touched for 6 months' });
const VERDICT = { agrees: ['Others agree', 'good'], differs: ['Something differs', 'warn'], closed: ['May have closed', 'bad'], not_found: ['Not found', ''] };
const CHECKS = { new: 'To look at', '': 'All', differs: 'Differs', closed: 'May have closed', not_found: 'Not found', agrees: 'Agrees', waiting: 'In line', failed: 'Went wrong' };
const FIX = { city: 'Town', lga: 'LGA', property_type: 'Kind of place' };
const AUDIENCE = { all: 'Every hotel', trial: 'Hotels on free trial', unpaid: 'Hotels that owe us', edge: 'Hotels with a hotel PC', cloud: 'Hotels that are online only' };
const LABELS = ['VIP', 'Call back', 'Needs training', 'Wants a visit', 'Complained', 'Do not disturb'];
const dollars = micro => '$' + ((micro || 0) / 1e6).toFixed(2);
const monthName = m => m ? new Date(m + '-15T12:00:00Z').toLocaleDateString('en-GB', { month: 'long', year: 'numeric', ...ZONE }) : '';
const hostOf = u => { try { return new URL(u).hostname.replace(/^www\./, ''); } catch (e) { return ''; } };
const safeLink = u => /^https?:\/\//i.test(u || '') ? u : '#';

// ---- notes on one hotel or record ----
function notesOf(kind, ref) { return { ...feed(() => '/notes?' + query({ kind, ref, size: 5, page: 1 }), { main: false, rows: false }), LABELS, label_: '', text: '', only: 5,
  async put() { if (await this.act('/notes', { kind, ref, label: this.label_, note: this.text }, 'Note kept')) { this.label_ = this.text = ''; this.reload(); } },
  async drop(n) { if (await this.ask('Remove this note?', 'It leaves the list. Who removed it is kept.', 'Remove', true) && await this.act('/notes/' + n.id + '/remove', {}, 'Removed')) this.reload(); } }; }
function allNotes() { return { ...feed(p => '/notes?' + query({ q: p.q, label: p.label, kind: p.kind, page: p.page, size: 20 })) }; }

// ---- data quality ----
function dataQuality() { return { ...feed(p => ({ '': '/guide/quality', states: '/guide/quality', phones: '/guide/same-phone?' + query({ page: p.page, size: 10 }), towns: p.state ? '/guide/town-names?' + query({ state: p.state }) : null })[p.view || '']), to_: {}, odd: true,
  share(n) { return this.d && this.d.total ? n * 100 / this.d.total : 0; },
  heat(n, all) { const s = all ? n / all : 0; return s > .75 ? 'bad' : s > .4 ? 'warn' : s > 0 ? '' : 'good'; },
  townList() { return (Array.isArray(this.d) ? this.d : []).filter(t => !this.odd || t.like); },
  async rename(t) {
    const to = (this.to_[t.town] ?? t.like ?? '').trim(); if (!to) return this.toast('Write how the town should read', true);
    if (await this.ask('Change “' + t.town + '” to “' + to + '”?', plural(t.n, 'record') + ' in ' + this.p.state + ' ' + (t.n === 1 ? 'changes' : 'change') + '. Imports leave it alone from then on.', 'Change') && await this.act('/guide/town-names', { state: this.p.state, from: t.town, to }, 'Changed')) this.reload();
  } }; }

// ---- the hotel checker ----
function checker() { let beat = null; return { ...feed(p => '/guide/checks?' + query({ is: p.is === undefined ? 'new' : p.is === 'all' ? '' : p.is, state: p.state, q: p.q, page: p.page, size: 10 })), VERDICT, CHECKS, c: null, f: null, n: 25,
  async start() { await this.sums(); beat = setInterval(() => { if (!document.hidden && this.tab === 'checker' && this.c && this.c.waiting && this.c.settings.running) { const was = this.c.done; this.sums().then(() => { if (this.c.done !== was) this.reload(); }); } }, 5000); },
  destroy() { clearInterval(beat); this.leaveFeed(); },
  async sums() { try { this.c = await this.api('GET', '/guide/check-counts'); if (!this.f) this.f = { key: '', running: this.c.settings.running, daily: this.c.settings.daily }; } catch (e) { this.err = e.message; } },
  is() { return this.p.is === undefined ? 'new' : this.p.is === 'all' ? '' : this.p.is; },
  async settings() { const r = await this.act('/check-settings', { key: this.f.key, running: this.f.running, daily: Number(this.f.daily) }, 'Saved'); if (r) { this.f.key = ''; this.sums(); } },
  async next() {
    const n = Math.min(500, Math.max(1, Number(this.n) || 1));
    if (!await this.ask('Look up ' + plural(n, 'hotel') + '?', 'Public records that were never checked go first' + (this.p.state ? ', in ' + this.p.state : '') + '. It costs roughly ' + '$' + (n * .035).toFixed(2) + ' at the AI service. Nothing is changed on the site.', 'Look them up')) return;
    const r = await this.act('/guide/checks', { next: n, state: this.p.state || '' }, 'In line'); if (r) { this.toast(plural(r.queued, 'hotel') + ' in line'); this.sums(); this.reload(); }
  },
  async drop() { if (await this.ask('Empty the line?', 'Hotels that were not looked up yet leave the line. Answers stay.', 'Empty it') && await this.act('/guide/checks/drop', {}, 'The line is empty')) { this.sums(); this.reload(); } },
  async pins() { const r = await this.act('/guide/pins-from-map', {}, 'Done'); if (r) this.toast(plural(r.proposed, 'position') + ' proposed. Each waits for a person'); },
  rows(x) { const f = x.found, c = f.compare || {}; return [['Name', x.name, f.name, c.name], ['Address', x.address, f.address, c.address], ['Town', x.city, f.town && { value: f.town }, c.town], ['State', x.state, f.state && { value: f.state }, c.state]]; },
  async useAddress(x) { if (await this.ask('Use this address?', '“' + x.found.address.value + '” takes the place of “' + (x.address || 'nothing') + '” at ' + x.name + '. Imports leave it alone from then on.', 'Use it') && await this.act('/guide/hotels/' + x.hotel_id, { name: x.name, state: x.state, city: x.city, lga: x.lga, address: x.found.address.value, property_type: x.property_type }, 'Address changed')) this.reload(); },
  async seen(x) { if (await this.act('/guide/checks/' + x.id + '/seen', {}, 'Done')) { this.sums(); this.reload(); } } }; }
// ---- where hotels are on the map (T109) ----
// Only approved positions are measured. The list holds proposals where the
// hotel's name and the road in its address both agree with our own map.
function positions() { return { ...feed(p => '/guide/positions/ready?' + query({ state: p.state, page: p.page, size: 20 })), c: null, on: [],
  got(d) { this.on = this.on.filter(id => d.rows.some(x => x.id === id)); }, // only what is on the screen
  async start() { try { this.c = await this.api('GET', '/guide/positions'); } catch (e) { this.err = e.message; } },
  share(n) { return this.c && this.c.all.records ? n * 100 / this.c.all.records : 0; },
  async look() { const r = await this.act('/guide/pins-from-map', {}, 'Done'); if (r) { this.toast(plural(r.proposed, 'new position') + ' proposed. Each waits for a person'); this.start(); this.reload(); } },
  async approve() {
    const n = this.on.length;
    if (!await this.ask('Put ' + plural(n, 'hotel') + ' on the map?', 'Say yes only if you looked at each one. Guests will be sent to these places.', 'Yes, I looked at each')) return;
    if (await this.act('/guide/positions/approve', { pins: this.d.rows.filter(x => this.on.includes(x.id)).map(x => ({ id: x.id, version: x.version })) }, plural(n, 'hotel') + ' now on the map')) { this.on = []; this.start(); this.reload(); }
  } }; }
// the checker's last answer and the landmarks of a record's positions
function recordCheck(id) { return { ...feed(() => '/guide/checks?' + query({ hotel: id, size: 1 }), { main: false, rows: false }), VERDICT, near: {},
  async start() { try { for (const x of await this.api('GET', '/guide/hotels/' + id + '/near')) this.near[x.id] = x.near; } catch (e) { /* only the landmarks */ } },
  async ask_() { const r = await this.act('/guide/checks', { ids: [id] }, 'In line'); if (r) { if (!r.queued) this.toast('It can’t be looked up: it is in line already, archived or registered', true); this.reload(); } } }; }

// ---- notices, setup, team, month, what we hold ----
function notices() { const day = n => new Date(Date.now() + n * 864e5).toLocaleDateString('sv-SE', ZONE); return { ...feed(p => '/notices?' + query({ page: p.page, size: 10 })), AUDIENCE, f: { title: '', body: '', audience: 'all', from: day(0), to: day(7) },
  async put() { if (await this.ask('Show this to ' + AUDIENCE[this.f.audience].toLowerCase() + '?', 'It appears at the top of the owner’s dashboard from ' + dayLabel(this.f.from) + ' to ' + dayLabel(this.f.to) + '. No SMS or email is sent.', 'Show it') && await this.act('/notices', this.f, 'The notice is up')) { this.f.title = this.f.body = ''; this.reload(); } },
  async end(n) { if (await this.ask('Take this notice down?', n.title, 'Take it down', true) && await this.act('/notices/' + n.id + '/end', {}, 'Taken down')) this.reload(); } }; }
const MONTH = [['Registered hotels', [['Joined', 'hotels_joined'], ['Registered in all', 'hotels_in_all'], ['Bills paid', 'bills_paid'], ['Subscriptions paid', 'subscriptions_kobo', 1]]], ['Guests', [['Online payments', 'guest_payments'], ['Paid to hotels', 'guest_payments_kobo', 1]]],
  ['Directory', [['Records added', 'records_added'], ['Made public', 'made_public'], ['Photos approved', 'photos_approved'], ['Phones and emails approved', 'contacts_approved'], ['Map pins approved', 'pins_approved'], ['Owners approved', 'owners_approved'], ['Web checks', 'web_checks'], ['Reports from guests', 'guest_reports']]],
  ['Messages and support', [['SMS sent', 'sms_sent'], ['Emails sent', 'emails_sent'], ['Failed messages', 'messages_failed'], ['Enquiries', 'enquiries'], ['Follow-ups closed', 'follow_ups_closed']]]];
function monthSheet() { return { ...feed(p => '/month?' + query({ month: p.month })), MONTH,
  months() { const out = [], d = new Date(); for (let i = 0; i < 13; i++) out.push(new Date(Date.UTC(d.getFullYear(), d.getMonth() - i, 15)).toISOString().slice(0, 7)); return out; },
  show(x, v) { return x[2] ? naira(v) : number(v); },
  change(x) { const a = this.d.now[x[1]] || 0, b = this.d.before[x[1]] || 0; return a === b ? 'the same' : (a > b ? '▲ ' : '▼ ') + this.show(x, Math.abs(a - b)); } }; }
