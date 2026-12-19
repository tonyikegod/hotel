// Maintenance (#/maintenance, T19): anyone reports a fault; managers give
// jobs out, close or cancel them and see the report; whoever is given a job
// starts it and marks it done. Kept apart from app.js; joined into the app
// with one line (...maintenancePage()).
function maintenancePage() {
  return {
    mt: { show: 'active', list: [], rooms: [], areas: [], staff: [] },
    mtNew: null, mtAct: { id: 0 }, // id 0: no action form open (never null, so the form's bindings never read null)
    mtRep: null, mtMonth: '',

    mtManager() { return this.has('maintenance.manage'); },
    mtRooms() { return this.has('maintenance.out_of_order'); },
    async loadMaintenance() {
      if (!this.mtNew) this.mtNewForm();
      if (!this.mtMonth) this.mtMonth = this.today.slice(0, 7);
      const [list, places] = await Promise.all([
        this.run(() => this.api('GET', '/maintenance?show=' + this.mt.show)),
        this.api('GET', '/maintenance/places').catch(() => ({ rooms: [], areas: [] })),
      ]);
      this.mt.list = list || []; this.mt.rooms = places.rooms; this.mt.areas = places.areas;
      if (this.param === 'new') this.$nextTick(() => { const el = document.getElementById('fault-new'); if (el) { el.scrollIntoView({ block: 'center' }); el.focus({ preventScroll: true }); } });
      if (this.mtManager() && this.has('housekeeping.assign') && !this.mt.staff.length) this.mt.staff = await this.api('GET', '/hk/staff').catch(() => []);
    },
    mtNewForm() { this.mtNew = { room_id: '', area: '', title: '', details: '', priority: 'normal', out_of_order: false }; },
    mtShow(which) { this.mt.show = which; this.mtAct = { id: 0 }; this.loadMaintenance(); },
    mtPlace(m) { return m.room_number ? 'Room ' + m.room_number : m.area; },
    mtStatus(s) { return { open: 'Not given out', assigned: 'Given out', in_progress: 'Being fixed', done: 'Fixed', cancelled: 'Cancelled' }[s] || label(s); },
    mtMine(m) { return m.assigned_staff_id === this.me.id || (!m.assigned_staff_id && m.status === 'open'); },
    async mtReport() {
      const n = this.mtNew;
      const body = { title: n.title, details: n.details, priority: n.priority, out_of_order: !!n.room_id && n.out_of_order };
      if (n.room_id) body.room_id = Number(n.room_id); else body.area = n.area;
      const saved = await this.run(() => this.api('POST', '/maintenance', body), 'Fault reported' + (body.out_of_order ? '; the room is out of order' : ''));
      if (saved) { this.mtNewForm(); this.mt.show = 'active'; this.loadMaintenance(); }
    },
    mtOpen(m, kind) {
      this.mtAct = { id: m.id, kind, what: this.mtPlace(m) + ': ' + m.title, staff_id: this.mt.staff.length ? String(this.mt.staff[0].id) : '', name: '', resolution: '', cost: '', reason: '' };
    },
    async mtDo(m, action, body, ok) {
      if (await this.run(() => this.api('POST', `/maintenance/${m.id || m}/${action}`, body || {}), ok)) { this.mtAct = { id: 0 }; this.loadMaintenance(); }
    },
    mtSubmit() {
      const a = this.mtAct;
      if (a.kind === 'assign') {
        const outside = a.staff_id === 'other';
        return this.mtDo(a.id, 'assign', outside ? { name: a.name } : { staff_id: Number(a.staff_id) }, 'Job given out');
      }
      if (a.kind === 'done') return this.mtDo(a.id, 'done', { resolution: a.resolution, cost_kobo: toKobo(a.cost) }, 'Marked as fixed');
      return this.mtDo(a.id, 'cancel', { reason: a.reason }, 'Request cancelled');
    },
    async mtLoadReport() {
      const from = this.mtMonth + '-01';
      const to = this.addDaysJS(from, 32).slice(0, 8) + '01';
      this.mtRep = await this.run(() => this.api('GET', `/reports/maintenance?from=${from}&to=${to}`));
    },
  };
}
