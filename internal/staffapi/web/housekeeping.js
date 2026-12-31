// Housekeeping (#/hk, T18): supervisors give rooms out, inspect them and see
// the supply report; housekeepers see "my rooms", start them and mark them
// done with the supplies used. Kept apart from app.js; joined into the app
// with one line (...housekeepingPage()).
function housekeepingPage() {
  return {
    hk: { date: '', tasks: [], staff: [], rooms: [], sel: {}, to: '', amen: [], items: [] },
    hkWant: 0, hkFin: null, hkBack: null, hkAm: null,
    hkQuery: '', hkFilter: '', hkRoomQuery: '', hkLoading: false, hkError: '', hkLoadedDate: '', hkRequest: 0, hkAssignError: '',
    hkRep: null, hkRp: { from: '', to: '', by: 'room' },

    hkSup() { return this.has('housekeeping.assign'); },
    hkReady() { return !!this.hkLoadedDate && !this.hkLoading && !this.hkError && this.hkLoadedDate === this.hk.date; },
    hkChangeDay() {
      this.hk.sel = {}; this.hkFin = null; this.hkBack = null;
      for (const name of ['mytasks', 'hktasks', 'hkrooms']) this.pageReset(name);
      return this.loadHK();
    },
    async loadHK() {
      if (!this.hk.date) this.hk.date = this.today;
      const date = this.hk.date, ask = ++this.hkRequest, supervisor = this.hkSup();
      this.hkLoading = true; this.hkError = ''; this.hkAssignError = '';
      try {
        const [tasks, amen, items, staff, rooms] = await Promise.all([
          this.api('GET', '/hk/tasks?date=' + encodeURIComponent(date)),
          this.api('GET', '/hk/amenities'),
          this.api('GET', '/hk/supplies'),
          supervisor ? this.api('GET', '/hk/staff').catch(() => null) : [],
          supervisor ? this.api('GET', '/board').catch(() => null) : [],
        ]);
        if (ask !== this.hkRequest || date !== this.hk.date) return;
        this.hk.tasks = tasks || []; this.hk.amen = amen || []; this.hk.items = items || [];
        this.hk.staff = staff || []; this.hk.rooms = rooms || [];
        this.hkLoadedDate = date;
        if (supervisor) {
          if (!staff || !rooms) this.hkAssignError = 'Room assignment data could not be loaded. Check your access or refresh.';
          if (!this.hk.to || (this.hk.to !== '0' && !this.hk.staff.some(s => String(s.id) === this.hk.to))) this.hk.to = this.hk.staff.length ? String(this.hk.staff[0].id) : '0';
          this.hk.sel = Object.fromEntries(this.hkPicked().map(id => [id, true]));
          if (!this.hkRp.from) { this.hkRp.from = this.today.slice(0, 8) + '01'; this.hkRp.to = this.addDaysJS(this.today, 1); }
        }
        const want = this.hkWant && this.hk.tasks.find(t => t.id === this.hkWant);
        this.hkWant = 0;
        if (want && !supervisor && !this.hkBlocked(want) && ['to_clean', 'cleaning'].includes(want.status)) {
          this.hkQuery = ''; this.hkFilter = '';
          this.pages.mytasks = Math.floor(this.hk.tasks.indexOf(want) / 10) + 1;
          this.hkOpenDone(want);
          this.$nextTick(() => { const el = document.getElementById('task-' + want.id); if (el) el.scrollIntoView({ block: 'center' }); });
        }
      } catch (e) {
        if (ask === this.hkRequest) this.hkError = e.message || 'Could not load cleaning tasks';
      } finally { if (ask === this.hkRequest) this.hkLoading = false; }
    },
    hkTask(roomID) { return this.hk.tasks.find(t => t.room_id === roomID); },
    hkBlocked(t) { return t.dnd || t.room_status === 'out_of_order'; },
    hkCount(status) { return this.hk.tasks.filter(t => !this.hkBlocked(t) && t.status === status).length; },
    hkTaskRows() {
      const q = this.hkQuery.trim().toLowerCase(), f = this.hkFilter;
      return this.hk.tasks.filter(t => (!q || [t.room_number, t.room_type, t.staff_name].some(v => String(v || '').toLowerCase().includes(q))) &&
        (!f || (f === 'blocked' ? this.hkBlocked(t) : !this.hkBlocked(t) && t.status === f)));
    },
    hkFilterTasks(status) { this.hkFilter = status; this.pageReset('mytasks'); this.pageReset('hktasks'); },
    hkRoomRows() {
      const q = this.hkRoomQuery.trim().toLowerCase();
      return this.hk.rooms.filter(r => !q || [r.number, r.type_name].some(v => String(v || '').toLowerCase().includes(q)));
    },
    hkAssignBlock(r) {
      if (r.dnd) return 'Do not disturb';
      const t = this.hkTask(r.id);
      if (t && t.status !== 'to_clean') return 'Already ' + this.hkWord(t.status).toLowerCase();
      if (this.hk.to === '0' && (!t || !t.staff_id)) return 'No assignment to take back';
      // Future scheduling is still allowed, but do not assign a room currently
      // out of order for cleaning today. Taking an assignment back is allowed.
      if (this.hk.date === this.today && r.hk_status === 'out_of_order' && this.hk.to !== '0') return 'Maintenance hold';
      return '';
    },
    hkWord(s) { return { to_clean: 'To clean', cleaning: 'Cleaning', done: 'Done, to inspect', inspected: 'Inspected' }[s] || label(s); },
    hkGuest(t) { return { in: 'Guest staying', out: 'Guest leaving today' }[t.guest] || 'Empty room'; },
    hkSupplies(list) { return (list || []).map(s => trimQty(s.qty) + ' ' + s.name).join(', '); },
    hkPicked() { return this.hk.rooms.filter(r => this.hk.sel[r.id] && !this.hkAssignBlock(r)).map(r => r.id); },
    hkClearPicked() { this.hk.sel = {}; },
    hkAssigneeChanged() { this.hk.sel = Object.fromEntries(this.hkPicked().map(id => [id, true])); },
    hkPickDirty() {
      this.hkClearPicked();
      for (const r of this.hkRoomRows()) {
        const t = this.hkTask(r.id);
        if (!this.hkAssignBlock(r) && r.hk_status === 'dirty' && (!t || !t.staff_id)) this.hk.sel[r.id] = true;
      }
    },
    async hkAssign() {
      if (!this.hkReady() || this.hkAssignError || this.busy) return;
      const ids = this.hkPicked();
      if (ids.length > 500) { this.toast('Choose no more than 500 rooms at a time', true); return; }
      if (!ids.length) { this.toast('Tick the rooms to give out first', true); return; }
      const who = this.hk.staff.find(s => String(s.id) === this.hk.to);
      const ok = await this.run(() => this.api('POST', '/hk/assign', { date: this.hk.date, room_ids: ids, staff_id: Number(this.hk.to) }),
        ids.length + (ids.length === 1 ? ' room' : ' rooms') + ' given to ' + (who ? who.name : 'nobody'));
      if (ok) { this.hkClearPicked(); this.loadHK(); }
    },
    async hkStart(t) {
      if (!this.hkReady() || this.busy || this.hkBlocked(t)) return;
      if (await this.run(() => this.api('POST', `/hk/tasks/${t.id}/start`), 'Room ' + t.room_number + ': cleaning')) this.loadHK();
    },
    hkOpenDone(t) {
      const std = (this.hk.amen.find(a => a.room_type_id === t.room_type_id) || { items: [] }).items;
      this.hkFin = { id: t.id, room: t.room_number, note: '', rows: std.map(s => ({ stock_item_id: s.stock_item_id, qty: s.qty })) };
    },
    hkItemName(id) { const it = this.hk.items.find(i => i.stock_item_id === Number(id)); return it ? it.name + ' (' + it.unit + ')' : ''; },
    async hkFinish() {
      const f = this.hkFin;
      if (!this.hkReady() || this.busy || !f) return;
      const task = this.hk.tasks.find(t => t.id === f.id);
      if (!task || this.hkBlocked(task)) { this.toast('Room is no longer available for cleaning', true); return; }
      const supplies = f.rows.filter(r => r.stock_item_id && Number(r.qty) > 0).map(r => ({ stock_item_id: Number(r.stock_item_id), qty: Number(r.qty) }));
      if (await this.run(() => this.api('POST', `/hk/tasks/${f.id}/done`, { supplies, note: f.note }), 'Room ' + f.room + ' cleaned')) {
        this.hkFin = null; this.loadHK();
      }
    },
    async hkPass(t) {
      if (!this.hkReady() || this.busy || this.hkBlocked(t)) return;
      if (await this.run(() => this.api('POST', `/hk/tasks/${t.id}/inspect`, { pass: true }), 'Room ' + t.room_number + ' inspected')) this.loadHK();
    },
    async hkSendBack() {
      const b = this.hkBack;
      if (!this.hkReady() || this.busy || !b) return;
      const task = this.hk.tasks.find(t => t.id === b.id);
      if (!task || this.hkBlocked(task)) { this.toast('Room is no longer available for inspection', true); return; }
      if (await this.run(() => this.api('POST', `/hk/tasks/${b.id}/inspect`, { pass: false, note: b.note }), 'Room ' + b.room + ' sent back to ' + b.who)) {
        this.hkBack = null; this.loadHK();
      }
    },
    hkEditAm(a) { this.hkAm = { room_type_id: a.room_type_id, name: a.room_type, rows: a.items.map(s => ({ stock_item_id: s.stock_item_id, qty: s.qty })) }; },
    async hkSaveAm() {
      const a = this.hkAm;
      const items = a.rows.filter(r => r.stock_item_id && Number(r.qty) > 0).map(r => ({ stock_item_id: Number(r.stock_item_id), qty: Number(r.qty) }));
      const saved = await this.run(() => this.api('POST', '/hk/amenities', { room_type_id: a.room_type_id, items }), 'Standard supplies saved for ' + a.name);
      if (saved) { this.hk.amen = saved; this.hkAm = null; }
    },
    async hkLoadReport() {
      const p = this.hkRp;
      this.hkRep = await this.run(() => this.api('GET', `/reports/supplies?from=${p.from}&to=${p.to}&by=${p.by}`));
    },
  };
}

// trimQty shows 2 rather than 2.000, and 0.5 as it is.
function trimQty(n) { return String(Math.round(Number(n) * 1000) / 1000); }
