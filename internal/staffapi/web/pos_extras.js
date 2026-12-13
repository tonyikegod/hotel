// Bar & restaurant extras (T22): the table map, held orders, discounts,
// split bills, and the Setup cards for tables, categories and shop sales.
// Kept apart from app.js; joined into the app with one line
// (...posExtrasPage()).
function posExtrasPage() {
  return {
    tables: [], posTab: 'orders', posAct: { kind: '' }, posClock: 0,
    pxCats: [], pxTables: [], pxSet: { allow_negative_stock: false }, cg: null, tb: null,

    // ---- the POS screen ----
    async loadPosExtras() {
      if (!this.outlet) { this.tables = []; return; }
      this.tables = (await this.api('GET', '/tables?outlet_id=' + this.outlet.id).catch(() => [])).filter(t => t.active);
      if (this.tables.length && this.posTab === 'orders' && !this.posTabChosen) this.posTab = 'tables';
      if (!this.tables.length && this.posTab === 'tables') this.posTab = 'orders';
      this.posClock = Date.now();
    },
    pickPosTab(t) { this.posTab = t; this.posTabChosen = true; },
    posMinutes(ts) { return Math.max(0, Math.round(((this.posClock || Date.now()) - new Date(ts).getTime()) / 60000)); },
    activeOrders() { return this.orders.filter(o => !o.held); },
    heldOrders() { return this.orders.filter(o => o.held); },
    async tableTap(t) {
      if (t.order_ref) {
        this.order = this.orders.find(o => o.ref === t.order_ref) || await this.run(() => this.api('GET', '/orders/' + t.order_ref));
        return;
      }
      const o = await this.run(() => this.api('POST', '/orders', { outlet_id: this.outlet.id, table_id: t.id }), t.name + ': new bill');
      if (o) { this.order = o; this.orders.push(o); this.loadPosExtras(); }
    },
    posClose() { this.posAct = { kind: '' }; },
    posUpdated(o, msg) { if (o) { this.order = o; this.posClose(); this.loadPos(); } return o; },

    holdOpen() { this.posAct = { kind: 'hold', label: this.order.held_label || this.order.label || '' }; },
    async holdSave() {
      const o = await this.run(() => this.api('POST', `/orders/${this.order.ref}/hold`, { label: this.posAct.label }), 'Order held');
      if (o) { this.order = null; this.$nextTick(() => this.posClose()); this.loadPos(); }
    },
    async resume(o) {
      const r = await this.run(() => this.api('POST', `/orders/${o.ref}/resume`, {}), 'Order resumed');
      if (r) { this.order = r; this.loadPos(); }
    },

    moveOpen() { this.posAct = { kind: 'move', table_id: this.order.table_id ? String(this.order.table_id) : '0' }; },
    async moveSave() {
      this.posUpdated(await this.run(() => this.api('POST', `/orders/${this.order.ref}/table`, { table_id: Number(this.posAct.table_id) }), 'Moved'));
    },

    discountOpen() {
      const o = this.order;
      this.posAct = { kind: 'discount', mode: o.discount_bp ? 'pct' : 'amount', value: o.discount_bp ? String(o.discount_bp / 100) : (o.discount_kobo ? String(o.discount_kobo / 100) : ''), reason: o.discount_reason || '' };
    },
    async discountSave(remove) {
      const a = this.posAct;
      const body = remove ? { reason: '' } : a.mode === 'pct'
        ? { rate_bp: Math.round(Number(String(a.value).replace(',', '.')) * 100), reason: a.reason }
        : { amount_kobo: toKobo(a.value), reason: a.reason };
      this.posUpdated(await this.run(() => this.api('POST', `/orders/${this.order.ref}/discount`, body), remove ? 'Discount removed' : 'Discount given'));
    },

    // Split by items: choose how many of each line move to a new bill.
    splitItemsOpen() {
      this.posAct = { kind: 'items', rows: this.liveLines().map(l => ({ id: l.id, name: l.name, max: l.qty, qty: 0 })) };
    },
    async splitItemsSave() {
      const moves = this.posAct.rows.filter(r => Number(r.qty) > 0).map(r => ({ line_id: r.id, qty: Number(r.qty) }));
      if (!moves.length) { this.toast('Choose what moves to the new bill', true); return; }
      const o = await this.run(() => this.api('POST', `/orders/${this.order.ref}/split-items`, { moves }), 'New bill made');
      if (o) { this.posClose(); await this.loadPos(); this.order = this.orders.find(x => x.ref === o.ref) || o; }
    },

    // Split by amount: equal parts (the kobo left over on the last) or typed
    // amounts, each paid its own way or charged to one room.
    async splitPayOpen() {
      this.posAct = { kind: 'amount', n: 2, parts: [] };
      this.splitEqual();
      if (!this.inHouse.length) this.inHouse = (await this.api('GET', '/in-house').catch(() => [])) || [];
    },
    splitEqual() {
      const a = this.posAct, total = this.order.total_kobo;
      const n = Math.min(20, Math.max(2, Number(a.n) || 2));
      const each = Math.floor(total / n);
      a.parts = Array.from({ length: n }, (_, i) => ({ amount: String((i === n - 1 ? total - each * (n - 1) : each) / 100), how: a.parts[i] ? a.parts[i].how : 'cash', booking_ref: a.parts[i] ? a.parts[i].booking_ref : '' }));
    },
    splitLeft() { return this.order && this.posAct.parts ? this.order.total_kobo - this.posAct.parts.reduce((s, p) => s + toKobo(p.amount), 0) : 0; },
    async splitPaySave() {
      const parts = this.posAct.parts.map(p => p.how === 'room' ? { amount_kobo: toKobo(p.amount), booking_ref: p.booking_ref } : { amount_kobo: toKobo(p.amount), method: p.how });
      const o = await this.run(() => this.api('POST', `/orders/${this.order.ref}/split-pay`, { parts }), 'Bill paid in ' + parts.length + ' parts');
      // The bill's panel goes first; the action form is reset after, so its
      // bindings never see a bill that is gone.
      if (o) { this.lastReceipt = o; this.order = null; this.inHouse = []; this.$nextTick(() => this.posClose()); this.loadPos(); }
    },
    payWords(o) {
      if (!o.payments || !o.payments.length) return o.status === 'charged' ? 'Charged to room ' + o.room_number : '';
      const parts = o.payments.map(p => method(p.method) + ' ' + naira(p.amount_kobo));
      if (o.charged_kobo > 0) parts.push('Room ' + o.room_number + ' ' + naira(o.charged_kobo));
      return parts.join(' · ');
    },

    // ---- Setup → Menu: categories, tables, shop sales ----
    async loadPosSetup() {
      const [cats, tables, set] = await Promise.all([
        this.api('GET', '/menu/categories').catch(() => []),
        this.api('GET', '/tables').catch(() => []),
        this.api('GET', '/settings/pos').catch(() => ({ allow_negative_stock: false })),
      ]);
      this.pxCats = cats; this.pxTables = tables; this.pxSet = set;
      const first = this.outlets[0] ? this.outlets[0].id : '';
      this.cg = { id: 0, outlet_id: first, name: '', sort: 0, active: true };
      this.tb = { id: 0, outlet_id: first, name: '', seats: 4, active: true };
    },
    catNames(outletID) { return this.pxCats.filter(c => c.outlet_id == outletID).map(c => c.name); },
    async saveCategory() {
      const c = this.cg;
      const ok = await this.run(() => this.api('POST', '/menu/categories', { ...c, outlet_id: Number(c.outlet_id), sort: Number(c.sort) || 0 }), 'Category saved');
      if (ok) { this.loadPosSetup(); this.allMenu = (await this.api('GET', '/menu?all=1').catch(() => this.allMenu)); }
    },
    async saveTableSetup() {
      const t = this.tb;
      const ok = await this.run(() => this.api('POST', '/tables', { ...t, outlet_id: Number(t.outlet_id), seats: Number(t.seats) || 0 }), 'Table saved');
      if (ok) this.loadPosSetup();
    },
    async savePosSettings() {
      const r = await this.run(() => this.api('POST', '/settings/pos', this.pxSet), 'Saved');
      if (r) this.pxSet = r;
    },
  };
}
