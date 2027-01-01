// Room power (T31, T32, rebuilt in #272 so that anybody can use it). app.js
// fetches this file, power.css and power.html the first time the screen is
// opened. The words are in docs/ui-words.md.
//
// A place is a room, or one thing in a shared space (corridor lights). The
// screen only says "On" or "Off" when the switch itself said so lately.
function powerPage() {
  const LOOK = { on: 'On', off: 'Off', part: 'Partly on', unsure: 'Not sure', silent: 'Not answering' };
  const word = on => on ? 'on' : 'off';
  return {
    pwTab: 'rooms', pwRooms: null, pwAt: '', pwOld: false, pwShow: 'all', pwFind: '', pwOpen: null, pwBack: null,
    pwPick: null, // choosing several: { key: true }
    pwAsk: null, pwReasonNow: '', pwOther: '', pwMins: 30, pwBusy: '', pinc: [], pastInc: [], pwPast: false, incNote: '',
    pwWhy: ['A guest asked', 'Repair work', 'Checking the room', 'Power problem', 'Something else'],
    pwLong: [[15, '15 minutes'], [30, '30 minutes'], [60, '1 hour'], [120, '2 hours'], [240, '4 hours']],

    // ---- loading: at once, then every 15 seconds while it is on the screen ----
    async loadPowerAll() {
      clearInterval(this.pwTimer);
      this.pwTimer = setInterval(() => { if (this.view !== 'power') clearInterval(this.pwTimer); else if (!document.hidden) this.pwLoad(); }, 15000);
      await this.pwLoad();
      if (this.pwTab !== 'rooms') this.pwGo(this.pwTab);
    },
    async pwLoad() {
      try {
        const [rooms, inc] = await Promise.all([this.api('GET', '/power/rooms'), this.has('power.cleaning') ? this.api('GET', '/power/incidents') : { incidents: [] }]);
        this.pwRooms = rooms; this.pinc = inc.incidents.filter(i => !i.resolved_at);
        this.pwAt = new Date().toISOString(); this.pwOld = false;
        if (this.pwOpen && !this.pwPlace()) this.pwClose();
      } catch (e) {
        this.pwOld = true;
        if (!this.pwRooms) this.toast(e.message, true);
      }
    },
    pwGo(tab) {
      this.pwTab = tab; this.pwPick = null;
      if (tab === 'times') { this.loadPower(); this.loadSchedules(); }
      if (tab === 'use') this.pwUseLoad();
      if (tab === 'setup') { this.loadPower(); this.pwSettings(); }
    },

    // ---- what each place is doing ----
    pwAll() {
      return (this.pwRooms || []).flatMap(r => r.id ? [{ ...r, key: 'r' + r.id, name: 'Room ' + r.number, short: r.number }]
        : r.devices.map(d => ({ id: 0, key: 'd' + d.id, name: d.name, short: d.name, devices: [d] })));
    },
    pwIn(p, show) { const s = this.pwState(p); return show === 'all' || (show === 'look' ? this.pwWrong(p) : show === 'on' ? s === 'on' || s === 'part' : s === 'off'); },
    pwPlaces(shared) {
      const q = this.pwFind.trim().toLowerCase();
      return this.pwAll().filter(p => shared === !p.id && p.name.toLowerCase().includes(q) && this.pwIn(p, this.pwShow));
    },
    pwCount(show) { return this.pwAll().filter(p => this.pwIn(p, show)).length; },
    pwPlace() { return this.pwOpen && this.pwAll().find(p => p.key === this.pwOpen) || null; },
    // What counts as the place's power: not the fridge that always stays on.
    pwMain(p) { const m = p.devices.filter(d => !d.must_stay_on); return m.length ? m : p.devices; },
    pwState(p) {
      const m = this.pwMain(p), on = m.filter(d => d.state === 'on').length;
      if (m.some(d => d.silent)) return 'silent';
      if (m.some(d => !d.fresh)) return 'unsure';
      return on === m.length ? 'on' : on ? 'part' : 'off';
    },
    pwWord(p) { return LOOK[this.pwState(p)]; },
    pwSoon(p) { return !!p.off_at && new Date(p.off_at) > new Date(); },
    pwOdd(p, d) { return d.fresh && !!d.want && d.state !== d.want && !(d.want === 'off' && this.pwSoon(p)); },
    pwWrong(p) { return p.devices.some(d => d.silent || this.pwOdd(p, d) || this.pinc.some(i => i.device_id === d.id)); },
    pwHand(p) { return p.devices.filter(d => d.by_hand_until && new Date(d.by_hand_until) > new Date()).map(d => d.by_hand_until).sort().pop() || ''; },
    // The line under a room's number.
    pwWho(p) {
      if (!p.id) return '';
      return p.guest ? 'Guest staying' : p.cleaning_until ? 'Being cleaned' : 'Empty';
    },
    pwNote(p) {
      const s = this.pwState(p), m = this.pwMain(p), seen = m.map(d => d.seen || '').sort()[0];
      if (s === 'silent' || s === 'unsure') return seen ? 'Last heard ' + fmtTime(seen) : 'Not heard yet';
      if (this.pwHand(p)) return 'By hand until ' + fmtTime(this.pwHand(p));
      if (p.cleaning_until) return 'On until ' + fmtTime(p.cleaning_until);
      if (this.pwSoon(p) && s !== 'off') return 'Goes off at ' + fmtTime(p.off_at);
      if (this.pwWrong(p)) return s === 'off' ? 'Should be on' : 'Should be off';
      return '';
    },
    // One sentence: why the power is as it is.
    pwSay(p) {
      const s = this.pwState(p), on = s === 'on' || s === 'part', hand = this.pwHand(p), auto = this.pwMain(p).some(d => d.auto);
      if (s === 'silent') return 'The switch is not answering, so nobody can tell from here whether the power is on.';
      if (s === 'unsure') return 'The switch has not answered in the last minutes, so this may have changed.';
      if (hand) return 'Somebody switched it by hand. ' + (auto ? 'At ' + fmtTime(hand) + ' it follows the guest again.' : '');
      if (p.cleaning_until && !on) return 'Asked to come on for cleaning by ' + p.cleaning_by + '. The switch has not said that it is on yet.';
      if (p.cleaning_until) return p.cleaning_by + ' is cleaning. The power goes off by itself at ' + fmtTime(p.cleaning_until) + '.';
      if (!p.id || !auto) return this.pwMain(p).every(d => d.must_stay_on) ? 'This always stays on.' : 'It changes only when somebody switches it, or at its daily times.';
      if (p.guest) return on ? 'A guest is staying here. The power stays on until they check out.' : 'A guest is staying here, but the power is off.';
      if (this.pwSoon(p) && on) return 'The guest has left. The power goes off by itself at ' + fmtTime(p.off_at) + '.';
      if (!this.pwWrong(p)) return on ? 'Nobody is staying here.' : 'Nobody is staying here. The power comes on by itself when a guest checks in.';
      return on ? 'Nobody is staying here, but the power is on.' : 'The power should be on.';
    },
    pwAgo(d) {
      if (!d.seen) return 'Not heard from it yet';
      const n = this.minutesAgo(d.seen);
      return (d.fresh ? 'Checked ' : 'Last heard ') + (n < 1 ? 'just now' : n < 60 ? this.plural(n, 'minute', 'minutes') + ' ago' : fmtTime(d.seen));
    },
    pwDevice(d) { return d.silent ? 'Not answering' : d.state === 'unknown' ? 'Not known yet' : (d.fresh ? '' : 'Was ') + word(d.state === 'on'); },
    // Most of them silent together: the Wi-Fi or the electricity, more likely
    // than so many broken switches. Which one can't be seen from here.
    pwDark() {
      const all = (this.pwRooms || []).flatMap(r => r.devices), dead = all.filter(d => d.silent).length;
      return dead >= 3 && dead * 2 >= all.length ? dead + ' of ' + all.length : '';
    },
    pwHead() {
      if (!this.pwRooms) return 'Asking the switches…';
      const n = this.pwCount('look'), w = this.pwAll().filter(p => this.pwState(p) === 'unsure' && !this.pwWrong(p)).length;
      if (n) return this.plural(n, 'place needs', 'places need') + ' a look';
      return w ? 'Waiting to hear from ' + this.plural(w, 'place', 'places') : 'Everything is as it should be';
    },

    // ---- one place ----
    pwTap(p, el) {
      if (this.pwPick) { this.pwPick[p.key] = !this.pwPick[p.key]; return; }
      this.pwOpen = p.key; this.pwBack = el; this.pwAsk = null; this.incNote = '';
      this.$nextTick(() => document.getElementById('pw-sheet')?.focus());
    },
    pwClose() { this.pwOpen = null; this.pwAsk = null; const b = this.pwBack; this.pwBack = null; this.$nextTick(() => b?.isConnected && b.focus()); },
    // The keyboard stays inside the open panel.
    pwKeep(e) {
      const all = [...e.currentTarget.querySelectorAll('button,input,select,a[href],summary')].filter(x => !x.disabled && x.offsetParent);
      const first = all[0], last = all[all.length - 1], at = document.activeElement;
      if (e.shiftKey && (at === first || at === e.currentTarget)) { e.preventDefault(); last.focus(); }
      else if (!e.shiftKey && at === last) { e.preventDefault(); first.focus(); }
    },
    pwTroubles(p) { return this.pinc.filter(i => p.devices.some(d => d.id === i.device_id)); },
    pwTrouble(i) {
      return i.kind === 'tamper' ? 'The power came on while the room was empty, ' + fmtTime(i.opened_at) + '. Look who is in the room. If it was cleaning or a repair, say so here.'
        : i.device_name + ' has not answered since ' + fmtTime(i.opened_at) + '.';
    },
    async resolveIncident(i) {
      if (await this.run(() => this.api('POST', `/power/incidents/${i.id}/resolve`, { note: this.incNote.trim() }), 'Marked as sorted')) { this.incNote = ''; this.pwLoad(); }
    },
    async pwCheck(p) {
      this.pwBusy = 'check';
      const r = await Promise.allSettled(p.devices.map(d => this.api('POST', `/power/${d.id}/check`, {})));
      this.pwBusy = '';
      const bad = r.filter(x => x.status === 'rejected').length;
      this.toast(!bad ? (r.length > 1 ? 'They all answer' : 'It answers') : bad === r.length ? 'Still no answer' : this.plural(bad, 'switch does', 'switches do') + ' not answer', !!bad);
      this.pwLoad();
    },
    async pwAuto(p) {
      const list = p.devices.filter(d => d.by_hand_until && new Date(d.by_hand_until) > new Date());
      this.pwBusy = 'auto';
      const ok = await this.run(async () => { for (const d of list) await this.api('POST', `/power/${d.id}/automatic`, {}); return true; }, p.id ? 'It follows the guest again' : 'Done');
      this.pwBusy = '';
      if (ok) this.pwLoad();
    },
    async pwClean(p, what) {
      this.pwBusy = 'clean';
      const ok = await this.run(() => this.api('POST', `/power/rooms/${p.id}/cleaning` + (what ? '/' + what : ''), {}),
        { '': 'Asking the switch to come on', more: 'You have more time', done: 'Thank you. The power goes off now.' }[what || '']);
      if (ok) { await this.pwLoad(); for (const ms of [1500, 5000]) setTimeout(() => this.view === 'power' && this.pwLoad(), ms); } // the switch answers a moment later
      this.pwBusy = '';
    },

    // ---- switching by hand: why, for how long, then what the switch said ----
    pwStart(on, places, device) {
      const ds = device ? [device] : places.flatMap(p => p.devices).filter(d => on || !d.must_stay_on);
      const one = places.length === 1 ? places[0] : null;
      this.pwReasonNow = ''; this.pwOther = ''; this.pwMins = 30;
      this.pwAsk = { on, ids: ds.map(d => d.id), step: 'ask', msg: '', bad: [], good: 0,
        room: !device && one && one.id && !on ? one.id : 0,
        what: device ? device.name : one ? (ds.length > 1 ? 'everything in ' + (one.id ? 'room ' + one.short : one.name) : ds[0]?.name) : this.plural(places.length, 'place', 'places'),
        guests: on ? 0 : places.filter(p => p.guest).length, auto: ds.some(d => d.auto) };
      this.$nextTick(() => document.getElementById('pw-why')?.focus());
    },
    pwReason() { return this.pwReasonNow === 'Something else' ? this.pwOther.trim() : this.pwReasonNow; },
    async pwSend(ids) {
      const a = this.pwAsk, body = { on: a.on, reason: this.pwReason(), minutes: this.pwMins };
      if (!body.reason || a.step === 'going') return;
      a.step = 'going';
      try {
        let res;
        if (a.room && !ids) res = await this.api('POST', `/power/rooms/${a.room}/off`, body);
        else if ((ids || a.ids).length > 1 || this.pwPick) res = await this.api('POST', '/power/bulk', { ...body, ids: ids || a.ids });
        else { await this.api('POST', `/power/${(ids || a.ids)[0]}/switch`, body); res = [{ ok: true }]; }
        res = res.filter(x => !x.kept);
        a.bad = res.filter(x => !x.ok); a.good = res.length - a.bad.length;
        a.step = a.bad.length ? 'bad' : 'done';
        a.msg = !a.bad.length ? (a.good > 1 ? 'Done. All ' + a.good + ' switches say they are ' : 'Done. The switch says it is ') + word(a.on) + '.'
          : a.good ? this.plural(a.good, 'switch is ', 'switches are ') + word(a.on) + '. ' + a.bad.length + ' did not confirm:' : 'No switch confirmed. The power may not have changed.';
      } catch (e) {
        a.step = 'bad'; a.bad = []; a.msg = e.message;
        a.final = ['no_permission', 'must_stay_on'].includes(e.code);
      }
      this.pwLoad();
      this.$nextTick(() => document.getElementById('pw-said')?.focus());
    },
    pwAgain() { this.pwSend(this.pwAsk.bad.length ? this.pwAsk.bad.map(x => x.device_id) : null); },
    pwAskEnd() { const many = this.pwPick && this.pwAsk.step !== 'ask'; this.pwAsk = null; if (many) this.pwPick = null; },
    pwPicked() { return this.pwPick ? this.pwAll().filter(p => this.pwPick[p.key]) : []; },

    pastText(i) { return (i.kind === 'tamper' ? 'Power on in an empty room: ' : 'Not answering: ') + (i.room_number ? 'room ' + i.room_number : i.device_name); },
    pwPastOpen(open) { this.pwPast = open; if (open) this.farList('incidents', '/power/incidents', v => { this.pastInc = v; }, 10); },

    // ---- daily times ----
    psched: [], pnew: { device_id: '', on_at: '18:00', off_at: '06:00' },
    async loadSchedules() { this.psched = (await this.run(() => this.api('GET', '/power/schedules'))) || []; },
    async addSchedule() {
      const s = await this.run(() => this.api('POST', '/power/schedules', { ...this.pnew, device_id: Number(this.pnew.device_id), enabled: true }), 'Saved');
      if (s) { this.pnew.device_id = ''; this.loadSchedules(); }
    },
    async toggleSchedule(s) {
      if (await this.run(() => this.api('POST', '/power/schedules', { ...s, enabled: !s.enabled }), s.enabled ? 'Paused' : 'On again')) this.loadSchedules();
    },
    async removeSchedule(s) {
      if (!await this.confirmAsk('Remove the daily times of ' + s.device_name + '?', { body: 'It stays as it is now until somebody switches it.', yes: 'Remove', danger: true })) return;
      if (await this.run(() => this.api('DELETE', `/power/schedules/${s.id}`), 'Removed')) this.loadSchedules();
    },

    // ---- electricity used ----
    pwSpan: 7, pwFrom: '', pwTo: '', pwUse: null, pwUseErr: '',
    async pwUseLoad() {
      if (this.pwSpan) { this.pwTo = this.today; this.pwFrom = addDays(this.today, 1 - this.pwSpan); }
      this.pwUseErr = '';
      try { this.pwUse = await this.api('GET', '/power/energy?from=' + encodeURIComponent(this.pwFrom) + '&to=' + encodeURIComponent(this.pwTo)); }
      catch (e) { this.pwUse = null; this.pwUseErr = e.message; }
    },
    units(n) { return n.toLocaleString('en-NG', { maximumFractionDigits: n < 10 ? 2 : 1 }) + (n === 1 ? ' unit' : ' units'); },
    pwWide(e, list) { const most = Math.max(...list.map(x => x.kwh), .001); return 'width:' + Math.max(1, e.kwh / most * 100).toFixed(1) + '%'; },
    pwCost(e) { return this.pwUse.price_kobo ? naira(Math.round(e.cost_kobo / 100) * 100) : ''; },

    // ---- set up ----
    pset: null, discovered: null,
    kindName(k) { return { ac: 'AC', lights: 'Lights', socket: 'Sockets', other: 'Everything else' }[k] || k; },
    async pwSettings() {
      const s = await this.run(() => this.api('GET', '/settings/power'));
      if (s) this.pset = { autoCorrect: s.auto_correct, kinds: s.kinds, off: Object.fromEntries(s.kinds.map(k => [k, s.checkout_off.includes(k)])),
        after: s.off_after_min || 2, clean: s.cleaning_min || 30, price: s.price_kobo ? s.price_kobo / 100 : '' };
    },
    async savePowerSettings() {
      const p = this.pset;
      if (await this.run(() => this.api('POST', '/settings/power', { checkout_off: p.kinds.filter(k => p.off[k]), auto_correct: p.autoCorrect,
        off_after_min: Math.round(+p.after), cleaning_min: Math.round(+p.clean), price_kobo: toKobo(p.price) || 0 }), 'Saved')) this.pwSettings();
    },
    async loadPower() {
      this.devices = (await this.run(() => this.api('GET', '/power'))) || [];
      if (this.has('power.manage') && !this.rooms.length && this.has('rooms.view')) this.rooms = (await this.run(() => this.api('GET', '/rooms'))) || [];
    },
    newDevice() { this.pd = { id: 0, name: '', room_id: '', device_id: '', local_key: '', ip: '', version: '3.5', switch_dp: '1', kind: '', auto: true, must_stay_on: false }; },
    editDevice(d) { this.pd = { ...d, room_id: d.room_id || '', local_key: '' }; },
    async saveDevice() {
      const d = this.pd;
      const ok = await this.run(() => this.api('POST', '/power', { ...d, auto: d.auto && !d.must_stay_on, room_id: d.room_id ? Number(d.room_id) : null }));
      if (!ok) return;
      this.pd = null; this.toast('Saved. Asking the switch…');
      await this.checkDevice(ok);
    },
    async checkDevice(d) {
      if (this.has('power.switch')) {
        try { const r = await this.api('POST', `/power/${d.id}/check`, {}); this.toast(d.name + ' answers. It is ' + r.state + '.'); }
        catch (e) { this.toast(d.name + ' does not answer yet. ' + e.message, true); }
      }
      this.loadPower(); this.pwLoad();
    },
    deviceError(d) { return /cannot reach|refused|timeout|no route|unreachable/i.test(d.last_error) ? 'It does not answer. Check that it has power and is on the hotel Wi-Fi.' : d.last_error; },
    async scanPower() { this.discovered = await this.run(() => this.api('GET', '/power/discovered')); this.loadPower(); },
    adoptDevice(f) {
      this.newDevice();
      Object.assign(this.pd, { name: f.name, device_id: f.device_id, ip: f.ip, version: f.version, room_id: f.room_id || '', auto: false });
      this.discovered = null;
    },
    async importDevices(ev) {
      const file = ev.target.files[0]; if (!file) return;
      const res = await fetch(BASE + '/power/import', { method: 'POST', headers: { Authorization: 'Bearer ' + this.token }, body: await file.text() });
      const data = await res.json().catch(() => ({}));
      ev.target.value = '';
      if (!res.ok) { this.toast(data.error || 'The file could not be read', true); return; }
      this.toast(data.added + ' added, ' + data.updated + ' updated'); this.loadPower(); this.pwLoad();
    },
    async importProject(form) {
      const data = form ? Object.fromEntries(new FormData(form)) : {};
      if (form) form.reset();
      const r = await this.run(() => this.api('POST', '/power/project', data));
      if (r) { this.toast(this.plural(r.devices, 'switch', 'switches') + ' saved. Check each one below.'); this.loadPower(); this.pwLoad(); }
    },
    async forgetProject() {
      if (!await this.confirmAsk('Delete the Tuya login from this PC?', { body: 'The switches you already added keep working.', yes: 'Delete', danger: true })) return;
      await this.run(() => this.api('DELETE', '/power/project'), 'Tuya login removed');
    },
  };
}
