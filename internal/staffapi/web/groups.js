// Group and multi-room bookings (T11): #/groups lists them, #/group/new books
// several rooms at once, #/group/<id> is the group's combined bill. Kept apart
// from app.js; joined into the app with one line (...groupsPage()).
function groupsPage() {
  return {
    groups: [], groupsAll: false, grp: null, gn: null, gpay: null, gedit: null, gadd: null, gFree: [],

    async loadGroups() {
      this.groups = (await this.run(() => this.api('GET', '/groups' + (this.groupsAll ? '?all=1' : '')))) || [];
    },
    async loadGroup() {
      this.grp = null; this.gn = null; this.gedit = null; this.gadd = null;
      if (this.param === 'new') return this.prepGroup();
      const g = await this.run(() => this.api('GET', '/groups/' + encodeURIComponent(this.param)));
      if (g) this.setGroup(g);
    },
    setGroup(g) {
      this.grp = g;
      this.gpay = { amount: g.balance_kobo > 0 ? String(g.balance_kobo / 100) : '', method: 'cash', reference: '' };
    },

    // ---- a new group ----
    async prepGroup() {
      this.gn = { name: '', company: '', contact_name: '', contact_phone: '', contact_email: '', notes: '',
        check_in: this.today, check_out: addDays(this.today, 1), picked: {}, deposit: '', deposit_method: 'cash' };
      this.types = (await this.run(() => this.api('GET', '/room-types'))) || [];
      this.loadGroupFree();
    },
    async loadGroupFree() {
      const n = this.gn;
      if (!n || n.check_out <= n.check_in) { this.gFree = []; return; }
      const q = new URLSearchParams({ check_in: n.check_in, check_out: n.check_out });
      this.gFree = ((await this.run(() => this.api('GET', '/free-rooms?' + q))) || []).filter(r => !r.occupied);
      for (const id of Object.keys(n.picked)) if (!this.gFree.some(r => r.id == id)) delete n.picked[id];
    },
    togglePick(r) {
      if (this.gn.picked[r.id]) delete this.gn.picked[r.id];
      else this.gn.picked[r.id] = { guest: '', rate: '' };
    },
    pickedCount() { return this.gn ? Object.keys(this.gn.picked).length : 0; },
    // At the price list's standard rate; weekends, seasons and taxes show on
    // the bill once booked.
    groupEstimate() {
      const n = this.gn, nn = nights(n.check_in, n.check_out);
      if (nn <= 0) return 0;
      return this.gFree.filter(r => n.picked[r.id]).reduce((sum, r) => {
        const own = toKobo(n.picked[r.id].rate);
        return sum + nn * (own > 0 ? own : this.rateOf(r.room_type_id));
      }, 0);
    },
    async createGroup() {
      const n = this.gn;
      const rooms = this.gFree.filter(r => n.picked[r.id]).map(r => ({
        room_id: r.id, rate_kobo: toKobo(n.picked[r.id].rate), guest: { name: n.picked[r.id].guest.trim() } }));
      const body = { name: n.name, company: n.company, notes: n.notes, check_in: n.check_in, check_out: n.check_out, rooms,
        contact: { name: n.contact_name, phone: n.contact_phone, email: n.contact_email },
        deposit_kobo: toKobo(n.deposit), deposit_method: toKobo(n.deposit) > 0 ? n.deposit_method : '' };
      const g = await this.run(() => this.api('POST', '/groups', body), rooms.length + ' rooms booked for ' + n.name);
      if (g) this.go('group', g.group.id);
      else this.loadGroupFree(); // a room may have gone: show what is free now
    },

    // ---- the group's bill ----
    groupRoomsIn(status) { return this.grp ? (this.grp.statuses[status] || 0) : 0; },
    async groupAction(action, body, done) {
      const g = await this.run(() => this.api('POST', `/groups/${this.grp.group.id}/${action}`, body || {}), done);
      if (g) { this.setGroup(g); this.refreshStatus(); }
      return g;
    },
    async checkInGroup() {
      const path = `/groups/${this.grp.group.id}/check-in`;
      const g = await this.sendRoom(path, {}, { wait: 'Check in the clean rooms, the others wait', room: 'Change a room in the list' });
      if (g === 'wait') {
        const w = await this.groupAction('check-in', { ready_only: true });
        if (w) this.toast(w.statuses.confirmed ? this.plural(w.statuses.confirmed, 'room is', 'rooms are') + ' still waiting. You will be told when each is ready.' : 'Group checked in');
        return w;
      }
      if (!g || g === 'room') return null;
      this.toast('Group checked in'); this.setGroup(g); this.refreshStatus();
      return g;
    },
    async checkOutGroup() {
      const g = this.grp, owing = g.rooms.filter(r => r.booking.status === 'checked_in').reduce((s, r) => s + r.balance_kobo, 0);
      if (owing > 0) {
        if (!this.has('booking.checkout_owing')) { this.toast('The group still owes ' + naira(owing) + '. Take payment first.', true); return; }
        if (!await this.confirmAsk('Check out the whole group while ' + naira(owing) + ' is still owed?', { body: 'The amount stays on the bills.', yes: 'Check out anyway', danger: true })) return;
        return this.groupAction('check-out', { force: true }, 'Group checked out');
      }
      return this.groupAction('check-out', {}, 'Group checked out');
    },
    payGroup() {
      const p = this.gpay;
      return this.groupAction('payments', { amount_kobo: toKobo(p.amount), method: p.method, reference: p.reference.trim() },
        naira(toKobo(p.amount)) + ' received');
    },
    editGroup() { const g = this.grp.group; this.gedit = { name: g.name, company: g.company, contact_name: g.contact_name, contact_phone: g.contact_phone, contact_email: g.contact_email, notes: g.notes }; },
    async saveGroup() {
      const g = await this.run(() => this.api('POST', '/groups/' + this.grp.group.id, this.gedit), 'Group saved');
      if (g) { this.setGroup(g); this.gedit = null; }
    },
    async addRoomForm() {
      this.gadd = { check_in: this.grp.check_in || this.today, check_out: this.grp.check_out || addDays(this.today, 1), room_id: '', guest: '' };
      if (this.gadd.check_out <= this.gadd.check_in) this.gadd.check_out = addDays(this.gadd.check_in, 1);
      this.loadAddFree();
    },
    async loadAddFree() {
      const a = this.gadd;
      if (!a || a.check_out <= a.check_in) { this.gFree = []; return; }
      const q = new URLSearchParams({ check_in: a.check_in, check_out: a.check_out });
      this.gFree = ((await this.run(() => this.api('GET', '/free-rooms?' + q))) || []).filter(r => !r.occupied);
    },
    async addGroupRoom() {
      const a = this.gadd, g = this.grp.group;
      // No name: the room goes on the group's contact.
      const guest = a.guest.trim() ? { name: a.guest.trim(), phone: g.contact_phone, email: g.contact_email } : {};
      const b = await this.run(() => this.api('POST', '/bookings', { room_id: Number(a.room_id), check_in: a.check_in, check_out: a.check_out,
        guest, group_id: g.id }), 'Room added to the group');
      if (b) { this.gadd = null; this.loadGroup(); }
    },
    extrasOf(r) { return r.charges_kobo - r.discounts_kobo; },
  };
}
