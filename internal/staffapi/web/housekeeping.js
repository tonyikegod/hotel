// Housekeeping (#/hk, T18): supervisors give rooms out, inspect them and see
// the supply report; housekeepers see "my rooms", start them and mark them
// done with the supplies used. Kept apart from app.js; joined into the app
// with one line (...housekeepingPage()).
function housekeepingPage() {
  return {
    hk: { date: '', tasks: [], staff: [], rooms: [], sel: {}, to: '', amen: [], items: [] },
    hkWant: 0, hkFin: null, hkBack: null, hkAm: null,
    hkRep: null, hkRp: { from: '', to: '', by: 'room' },

    hkSup() { return this.has('housekeeping.assign'); },
    async loadHK() {
      if (!this.hk.date) this.hk.date = this.today;
      const q = '?date=' + this.hk.date;
      const [tasks, amen, items] = await Promise.all([
        this.run(() => this.api('GET', '/hk/tasks' + q)),
        this.api('GET', '/hk/amenities').catch(() => []),
        this.api('GET', '/hk/supplies').catch(() => []),
      ]);
      this.hk.tasks = tasks || []; this.hk.amen = amen; this.hk.items = items;
      const want = this.hkWant && this.hk.tasks.find(t => t.id === this.hkWant); // from the dashboard's Done button
      this.hkWant = 0;
      if (want) { this.hkOpenDone(want); this.$nextTick(() => { const el = document.getElementById('task-' + want.id); if (el) el.scrollIntoView({ block: 'center' }); }); }
      if (this.hkSup()) {
        const [staff, rooms] = await Promise.all([this.api('GET', '/hk/staff').catch(() => []), this.api('GET', '/board').catch(() => [])]);
        this.hk.staff = staff; this.hk.rooms = rooms;
        if (!this.hk.to && staff.length) this.hk.to = String(staff[0].id);
        if (!this.hkRp.from) { this.hkRp.from = this.today.slice(0, 8) + '01'; this.hkRp.to = this.addDaysJS(this.today, 1); }
      }
    },
    hkTask(roomID) { return this.hk.tasks.find(t => t.room_id === roomID); },
    hkCount(status) { return this.hk.tasks.filter(t => !t.dnd && t.status === status).length; },
    hkWord(s) { return { to_clean: 'To clean', cleaning: 'Cleaning', done: 'Done, to inspect', inspected: 'Inspected' }[s] || label(s); },
    hkGuest(t) { return { in: 'Guest staying', out: 'Guest leaving today' }[t.guest] || 'Empty room'; },
    hkSupplies(list) { return (list || []).map(s => trimQty(s.qty) + ' ' + s.name).join(', '); },
    hkPicked() { return Object.keys(this.hk.sel).filter(k => this.hk.sel[k]).map(Number); },
    hkPickDirty() {
      for (const r of this.hk.rooms) {
        const t = this.hkTask(r.id);
        this.hk.sel[r.id] = !r.dnd && r.hk_status === 'dirty' && (!t || !t.staff_id);
      }
    },
    async hkAssign() {
      const ids = this.hkPicked();
      if (!ids.length) { this.toast('Tick the rooms to give out first', true); return; }
      const who = this.hk.staff.find(s => String(s.id) === this.hk.to);
      const ok = await this.run(() => this.api('POST', '/hk/assign', { date: this.hk.date, room_ids: ids, staff_id: Number(this.hk.to) }),
        ids.length + (ids.length === 1 ? ' room' : ' rooms') + ' given to ' + (who ? who.name : 'nobody'));
      if (ok) { for (const k in this.hk.sel) this.hk.sel[k] = false; this.loadHK(); }
    },
    async hkStart(t) {
      if (await this.run(() => this.api('POST', `/hk/tasks/${t.id}/start`), 'Room ' + t.room_number + ': cleaning')) this.loadHK();
    },
    hkOpenDone(t) {
      const std = (this.hk.amen.find(a => a.room_type_id === t.room_type_id) || { items: [] }).items;
      this.hkFin = { id: t.id, room: t.room_number, note: '', rows: std.map(s => ({ stock_item_id: s.stock_item_id, qty: s.qty })) };
    },
    hkItemName(id) { const it = this.hk.items.find(i => i.stock_item_id === Number(id)); return it ? it.name + ' (' + it.unit + ')' : ''; },
    async hkFinish() {
      const f = this.hkFin;
      const supplies = f.rows.filter(r => r.stock_item_id && Number(r.qty) > 0).map(r => ({ stock_item_id: Number(r.stock_item_id), qty: Number(r.qty) }));
      if (await this.run(() => this.api('POST', `/hk/tasks/${f.id}/done`, { supplies, note: f.note }), 'Room ' + f.room + ' cleaned')) {
        this.hkFin = null; this.loadHK();
      }
    },
    async hkPass(t) {
      if (await this.run(() => this.api('POST', `/hk/tasks/${t.id}/inspect`, { pass: true }), 'Room ' + t.room_number + ' inspected')) this.loadHK();
    },
    async hkSendBack() {
      const b = this.hkBack;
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
