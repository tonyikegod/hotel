// Maintenance (#/maintenance, T19): anyone reports a fault; managers give
// jobs out, close or cancel them and see the report; whoever is given a job
// starts it and marks it done. Kept apart from app.js; joined into the app
// with one line (...maintenancePage()).
function maintenancePage() {
  return {
    mt: { show: 'active', list: [], rooms: [], areas: [], staff: [] },
    mtNew: null, mtAct: { id: 0 }, // id 0: no action form open (never null, so the form's bindings never read null)
    mtRep: null, mtMonth: '',
    mtNewOpen: false, mtRoomFilter: '', mtListLoading: false, mtListError: '', mtListRequest: 0,
    mtPlacesLoading: false, mtPlacesError: '', mtPlacesRequest: 0,

    mtManager() { return this.has('maintenance.manage'); },
    mtRooms() { return this.has('maintenance.out_of_order'); },
    async loadMaintenance(fromRoute = true) {
      if (!this.mtNew) this.mtNewForm();
      if (!this.mtMonth) this.mtMonth = this.today.slice(0, 7);
      if (fromRoute && this.param === 'new') this.mtOpenReport();
      const request = ++this.mtPlacesRequest;
      this.mtPlacesLoading = true; this.mtPlacesError = '';
      const places = this.api('GET', '/maintenance/places').then(p => {
        if (request !== this.mtPlacesRequest) return;
        this.mt.rooms = p.rooms || []; this.mt.areas = p.areas || [];
      }).catch(e => { if (request === this.mtPlacesRequest) this.mtPlacesError = e.message || 'Could not load locations'; })
        .finally(() => { if (request === this.mtPlacesRequest) this.mtPlacesLoading = false; });
      const staff = this.mtManager() && this.has('housekeeping.assign') && !this.mt.staff.length ?
        this.api('GET', '/hk/staff').then(v => { this.mt.staff = v || []; }).catch(() => {}) : Promise.resolve();
      await Promise.all([this.mtLoadList(), places, staff]);
    },
    async mtLoadList() {
      const ask = ++this.mtListRequest;
      this.mtListLoading = true; this.mtListError = '';
      const q = new URLSearchParams({ show: this.mt.show });
      if (this.mtRoomFilter) q.set('room_id', this.mtRoomFilter);
      const r = await this.farList('faults', '/maintenance?' + q, v => { this.mt.list = v || []; });
      if (ask !== this.mtListRequest) return;
      this.mtListLoading = false;
      if (!r) this.mtListError = 'Could not load the repair queue. Refresh to try again.';
    },
    mtNewForm() { this.mtNew = { room_id: '', area: '', title: '', details: '', priority: 'normal', out_of_order: false }; },
    mtOpenReport() {
      if (!this.mtNew) this.mtNewForm();
      this.mtNewOpen = true;
      this.$nextTick(() => { const el = document.getElementById('fault-new'); if (el) { el.scrollIntoView({ block: 'nearest' }); el.focus({ preventScroll: true }); } });
    },
    mtReportRoom(id) {
      this.mtNewForm(); this.mtNew.room_id = String(id); this.mtNewOpen = true;
      this.tile = null; this.go('maintenance', 'new');
    },
    mtShow(which) { this.mt.show = which; this.mtAct = { id: 0 }; return this.mtLoadList(); },
    mtFilterRoom() { this.mtAct = { id: 0 }; return this.mtLoadList(); },
    mtQueueTotal() { return this.far.faults ? this.far.faults.total : this.mt.list.length; },
    mtPlace(m) { return m.room_number ? 'Room ' + m.room_number : m.area; },
    mtStatus(s) { return { open: 'Not given out', assigned: 'Given out', in_progress: 'Being fixed', done: 'Fixed', cancelled: 'Cancelled' }[s] || label(s); },
    mtMine(m) { return m.assigned_staff_id === this.me.id || (!m.assigned_staff_id && m.status === 'open'); },
    async mtReport() {
      if (this.busy || this.mtPlacesLoading || this.mtPlacesError) return;
      const n = this.mtNew;
      const body = { title: n.title, details: n.details, priority: n.priority, out_of_order: !!n.room_id && this.mtRooms() && n.out_of_order };
      if (n.room_id) body.room_id = Number(n.room_id); else body.area = n.area;
      const saved = await this.run(() => this.api('POST', '/maintenance', body), 'Fault reported' + (body.out_of_order ? '; the room is out of order' : ''));
      if (saved) { this.mtNewForm(); this.mtNewOpen = false; this.mt.show = 'active'; this.mtRoomFilter = ''; this.mtAct = { id: 0 }; this.pageReset('faults'); this.mtLoadList(); }
    },
    mtOpen(m, kind) {
      this.mtAct = { id: m.id, kind, what: this.mtPlace(m) + ': ' + m.title, holdOn: !m.out_of_order, staff_id: m.assigned_staff_id && this.mt.staff.some(s => s.id === m.assigned_staff_id) ? String(m.assigned_staff_id) : ((!m.assigned_staff_id && m.assigned_to) || !this.mt.staff.length ? 'other' : String(this.mt.staff[0].id)), name: !m.assigned_staff_id ? (m.assigned_to || '') : '', resolution: '', cost: '', reason: '' };
    },
    async mtDo(m, action, body, ok) {
      if (this.busy || this.mtListLoading || this.mtListError) return;
      if (await this.run(() => this.api('POST', `/maintenance/${m.id || m}/${action}`, body || {}), ok)) { this.mtAct = { id: 0 }; this.mtLoadList(); }
    },
    mtSubmit() {
      const a = this.mtAct;
      if (a.kind === 'assign') {
        const outside = a.staff_id === 'other';
        return this.mtDo(a.id, 'assign', outside ? { name: a.name } : { staff_id: Number(a.staff_id) }, 'Job given out');
      }
      if (a.kind === 'hold') return this.mtDo(a.id, 'out-of-order', { on: a.holdOn }, a.holdOn ? 'Maintenance hold placed' : 'This maintenance hold released; check room readiness before assigning a guest');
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
