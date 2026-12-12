// Staff app. Served by the hotel server (works with no internet) and, for
// cloud-only hotels, by the VPS. All calls go to ./api/v1 next to this page.
const BASE = location.pathname.replace(/[^/]*$/, '') + 'api/v1';
const KEY = 'hms_token:' + BASE;

const naira = k => '₦' + ((k || 0) / 100).toLocaleString('en-NG', { minimumFractionDigits: (k % 100) ? 2 : 0, maximumFractionDigits: 2 });
const toKobo = v => Math.round(parseFloat(String(v ?? '').replace(/[, ₦]/g, '')) * 100) || 0;
const fmtDate = s => s ? new Date(s + 'T00:00:00').toLocaleDateString('en-GB', { weekday: 'short', day: 'numeric', month: 'short' }) : '';
const fmtTime = s => s ? new Date(s).toLocaleString('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '';
const addDays = (d, n) => { const x = new Date(d + 'T00:00:00Z'); x.setUTCDate(x.getUTCDate() + n); return x.toISOString().slice(0, 10); };
const label = s => (s || '').replace(/_/g, ' ');
const nights = (a, b) => Math.round((new Date(b) - new Date(a)) / 86400000);
const METHODS = { cash: 'Cash', pos: 'POS / card', transfer: 'Bank transfer', paystack: 'Paystack (online)', other: 'Other' };
const method = m => METHODS[m] || label(m);

function app() {
  return {
    token: localStorage.getItem(KEY) || '',
    me: null, hotel: '', today: '', status: {},
    view: '', param: '', busy: false, error: '', toasts: [],
    theme: localStorage.getItem('hms_theme') || 'dark',
    login: { username: '', password: '' },

    dash: null,
    board: [], tile: null, hkNote: '',
    bookings: [], bf: { from: '', to: '', status: '', q: '' },
    folio: null, line: { kind: 'payment', method: 'cash', amount: '', description: '', reference: '' },
    cancelReason: '',
    nb: null, freeRooms: [], types: [],
    report: null, month: '',
    tab: 'types', rooms: [], staff: [], audit: [],
    rt: {}, rm: {}, sf: {}, editing: null,

    outlets: [], outlet: null, menu: [], cat: '', orders: [], closed: [], order: null, newLabel: '', inHouse: [], chargeRef: '',
    tickets: [], kitchenTimer: null,
    stock: [], item: null, moves: [], mv: { kind: 'receive', qty: '', note: '' }, si: {},
    om: {}, ol: { id: 0, name: '', active: true }, allMenu: [],
    seasons: [], taxes: [], se: {}, tx: {}, quote: null,
    devices: [], pd: null, importText: '',
    bk: { available: false, status: {} }, bkFolder: '', bkLast: '',

    naira, fmtDate, fmtTime, label, nights, method, addDaysJS: addDays,

    async init() {
      document.documentElement.dataset.theme = this.theme;
      window.addEventListener('hashchange', () => this.route());
      if (this.token) await this.loadMe();
      this.route();
      setInterval(() => { if (this.me) this.refreshStatus(); }, 15000);
    },

    async api(method, path, body) {
      const headers = { 'Content-Type': 'application/json' };
      if (this.token) headers.Authorization = 'Bearer ' + this.token;
      let res;
      try {
        res = await fetch(BASE + path, { method, headers, body: body ? JSON.stringify(body) : undefined });
      } catch (e) {
        throw new Error('Cannot reach the hotel server. Check the network cable or Wi-Fi.');
      }
      const data = await res.json().catch(() => ({}));
      if (res.status === 401 && path !== '/auth/login') { this.logout(); throw new Error('Please log in again'); }
      if (!res.ok) { const e = new Error(data.error || ('Error ' + res.status)); e.code = data.code; throw e; }
      return data;
    },
    toast(msg, bad) {
      const t = { id: Math.random(), msg, bad };
      this.toasts.push(t);
      setTimeout(() => { this.toasts = this.toasts.filter(x => x.id !== t.id); }, bad ? 6000 : 3500);
    },
    async run(fn, ok) {
      this.busy = true;
      try { const r = await fn(); if (ok) this.toast(ok); return r; }
      catch (e) { this.toast(e.message, true); return null; }
      finally { this.busy = false; }
    },
    setTheme() {
      this.theme = this.theme === 'dark' ? 'light' : 'dark';
      localStorage.setItem('hms_theme', this.theme);
      document.documentElement.dataset.theme = this.theme;
    },

    // ---- session ----
    async doLogin() {
      this.error = '';
      try {
        const r = await this.api('POST', '/auth/login', this.login);
        this.token = r.token; localStorage.setItem(KEY, r.token);
        this.login.password = '';
        await this.loadMe();
        location.hash = '#/' + this.home();
        this.route();
      } catch (e) { this.error = e.message; }
    },
    logout() { this.token = ''; this.me = null; localStorage.removeItem(KEY); },
    async loadMe() {
      try {
        const r = await this.api('GET', '/me');
        this.me = r.staff; this.hotel = r.hotel; this.today = r.today;
        document.title = r.hotel + ' · HMS';
        this.refreshStatus();
      } catch (e) { }
    },
    async refreshStatus() { try { this.status = await this.api('GET', '/status'); } catch (e) { } },
    can(...roles) { return !!this.me && roles.includes(this.me.role); },
    home() {
      const r = this.me && this.me.role;
      return { housekeeping: 'rooms', pos: 'pos', kitchen: 'kitchen', store: 'stock' }[r] || 'today';
    },
    link() {
      const s = this.status;
      if (s.mode === 'cloud') return { cls: 'ok', text: 'Cloud' };
      if (!s.paired) return { cls: 'warn', text: 'Not connected to cloud' };
      if (s.online) return { cls: 'ok', text: s.online_booking_live ? 'Online · web booking on' : 'Online · web booking off' };
      return { cls: 'bad', text: 'Offline · desk works, web booking paused' };
    },

    // ---- routing: #/view/param ----
    route() {
      if (!this.me) return;
      const parts = location.hash.replace(/^#\/?/, '').split('/');
      this.view = parts[0] || this.home();
      this.param = decodeURIComponent(parts[1] || '');
      this.tile = null; this.editing = null;
      this.load();
    },
    go(view, param) { location.hash = '#/' + view + (param ? '/' + encodeURIComponent(param) : ''); },
    async load() {
      clearInterval(this.kitchenTimer);
      switch (this.view) {
        case 'pos': return this.loadPos();
        case 'kitchen':
          this.loadKitchen();
          this.kitchenTimer = setInterval(() => this.loadKitchen(true), 5000);
          return;
        case 'stock': return this.loadStock();
        case 'power': return this.loadPower();
        case 'today': this.dash = await this.run(() => this.api('GET', '/today')); break;
        case 'rooms': this.board = (await this.run(() => this.api('GET', '/board'))) || []; break;
        case 'bookings': return this.loadBookings();
        case 'booking': return this.loadFolio();
        case 'new': return this.prepNew();
        case 'reports': return this.loadReport();
        case 'setup': return this.loadSetup();
        case 'audit': this.audit = (await this.run(() => this.api('GET', '/audit'))) || []; break;
      }
    },

    // ---- front desk actions ----
    async act(ref, action, body) {
      const b = await this.run(() => this.api('POST', `/bookings/${ref}/${action}`, body || {}), label(action) + ' done');
      if (b) { this.refreshStatus(); this.load(); }
      return b;
    },
    async checkOut(f) {
      if (f.balance_kobo > 0) {
        if (!this.can('admin')) { this.toast('Guest still owes ' + naira(f.balance_kobo) + '. Take payment first.', true); return; }
        if (!confirm('Guest still owes ' + naira(f.balance_kobo) + '. Check out anyway?')) return;
        return this.act(f.booking.ref, 'check-out', { force: true });
      }
      return this.act(f.booking.ref, 'check-out');
    },

    // ---- room board ----
    openTile(t) { this.tile = t; this.hkNote = t.hk_note || ''; },
    async setHK(status) {
      const ok = await this.run(() => this.api('POST', `/rooms/${this.tile.id}/housekeeping`, { status, note: this.hkNote }), 'Room ' + this.tile.number + ' is ' + label(status));
      if (ok) { this.tile = null; this.load(); }
    },
    boardCount(state) { return this.board.filter(t => t.state === state).length; },

    // ---- bookings ----
    async loadBookings() {
      if (!this.bf.from) { this.bf.from = addDays(this.today, -7); this.bf.to = addDays(this.today, 30); }
      if (this.bf.q.trim().length >= 2) {
        this.bookings = (await this.run(() => this.api('GET', '/bookings/search?q=' + encodeURIComponent(this.bf.q)))) || [];
        return;
      }
      const q = new URLSearchParams({ from: this.bf.from, to: this.bf.to, status: this.bf.status });
      this.bookings = (await this.run(() => this.api('GET', '/bookings?' + q))) || [];
    },
    async loadFolio() {
      this.folio = await this.run(() => this.api('GET', '/bookings/' + this.param));
      this.line = { kind: 'payment', method: 'cash', amount: '', description: '', reference: '' };
      if (this.folio && this.folio.balance_kobo > 0) this.line.amount = String(this.folio.balance_kobo / 100);
    },
    async addLine() {
      const l = this.line;
      const body = { kind: l.kind, amount_kobo: toKobo(l.amount), description: l.description, reference: l.reference };
      if (l.kind === 'payment' || l.kind === 'refund') body.method = l.method;
      const f = await this.run(() => this.api('POST', `/bookings/${this.param}/folio`, body), label(l.kind) + ' posted');
      if (f) { this.folio = f; this.line = { kind: 'payment', method: 'cash', amount: '', description: '', reference: '' }; }
    },
    async voidLine(id) {
      const reason = prompt('Why is this line being voided?');
      if (!reason) return;
      const f = await this.run(() => this.api('POST', `/bookings/${this.param}/folio/${id}/void`, { reason }), 'Line voided');
      if (f) this.folio = f;
    },
    async cancelBooking(ref) {
      const reason = prompt('Reason for cancelling?');
      if (reason === null) return;
      return this.act(ref, 'cancel', { reason });
    },

    // ---- new booking ----
    async prepNew() {
      this.quote = null;
      this.nb = { check_in: this.today, check_out: addDays(this.today, 1), room_id: '', rate: '', name: '', phone: '', email: '',
        check_in_now: true, deposit: '', deposit_method: 'cash' };
      this.types = (await this.run(() => this.api('GET', '/room-types'))) || [];
      this.loadFree();
    },
    async loadFree() {
      if (!this.nb || this.nb.check_out <= this.nb.check_in) { this.freeRooms = []; return; }
      const q = new URLSearchParams({ check_in: this.nb.check_in, check_out: this.nb.check_out });
      this.freeRooms = (await this.run(() => this.api('GET', '/free-rooms?' + q))) || [];
      if (!this.freeRooms.find(r => r.id == this.nb.room_id)) this.nb.room_id = '';
      this.pickRoom();
    },
    rateOf(typeId) { const t = this.types.find(t => t.id == typeId); return t ? t.rate_kobo : 0; },
    async pickRoom() {
      this.quote = null;
      const r = this.freeRooms.find(r => r.id == this.nb.room_id);
      if (!r || this.nb.check_out <= this.nb.check_in) return;
      const q = new URLSearchParams({ room_type_id: r.room_type_id, check_in: this.nb.check_in, check_out: this.nb.check_out });
      this.quote = await this.run(() => this.api('GET', '/quote?' + q));
    },
    nbTotal() {
      const n = nights(this.nb.check_in, this.nb.check_out);
      if (n <= 0) return 0;
      if (toKobo(this.nb.rate) > 0) return n * toKobo(this.nb.rate);
      return this.quote ? this.quote.room_kobo : 0;
    },
    async createBooking() {
      const n = this.nb;
      const body = { room_id: Number(n.room_id), check_in: n.check_in, check_out: n.check_out,
        guest: { name: n.name, phone: n.phone, email: n.email }, rate_kobo: toKobo(n.rate),
        check_in_now: n.check_in === this.today && n.check_in_now,
        deposit_kobo: toKobo(n.deposit), deposit_method: toKobo(n.deposit) > 0 ? n.deposit_method : '' };
      const b = await this.run(() => this.api('POST', '/bookings', body), 'Booking created');
      if (b) this.go('booking', b.ref);
    },

    // ---- reports ----
    async loadReport() {
      if (!this.month) this.month = this.today.slice(0, 7);
      const from = this.month + '-01';
      const d = new Date(from + 'T00:00:00Z'); d.setUTCMonth(d.getUTCMonth() + 1);
      const to = d.toISOString().slice(0, 10);
      this.report = await this.run(() => this.api('GET', `/reports/summary?from=${from}&to=${to}`));
    },

    // ---- setup ----
    async loadSetup() {
      this.types = (await this.run(() => this.api('GET', '/room-types'))) || [];
      this.rooms = (await this.run(() => this.api('GET', '/rooms'))) || [];
      if (this.can('admin')) this.staff = (await this.run(() => this.api('GET', '/staff'))) || [];
      if (this.can('admin')) this.loadBackup();
      this.rt = { id: 0, name: '', rate: '', weekend: '', capacity: 2, description: '', sell_online: true };
      this.seasons = (await this.run(() => this.api('GET', '/seasons'))) || [];
      this.taxes = (await this.run(() => this.api('GET', '/taxes'))) || [];
      this.se = { id: 0, name: '', start_date: this.today, end_date: this.today, room_type_id: '', rate: '', adjust_pct: 0, active: true };
      this.tx = { id: 0, name: '', pct: '', applies_to: 'all', active: true, effective_from: this.today };
      this.rm = { id: 0, number: '', room_type_id: this.types[0]?.id || '', active: true };
      this.sf = { username: '', full_name: '', role: 'frontdesk', password: '' };
      this.outlets = (await this.run(() => this.api('GET', '/outlets'))) || [];
      this.allMenu = (await this.run(() => this.api('GET', '/menu?all=1'))) || [];
      if (!this.stock.length) this.stock = (await this.run(() => this.api('GET', '/stock'))) || [];
      this.ol = { id: 0, name: '', active: true };
      this.om = { id: 0, outlet_id: this.outlets[0]?.id || '', name: '', category: '', price: '', kitchen: false, stock_item_id: '', stock_qty: 1, active: true };
    },
    async saveOutlet() {
      const ok = await this.run(() => this.api('POST', '/outlets', this.ol), 'Outlet saved');
      if (ok) this.loadSetup();
    },
    editMenu(m) { this.om = { ...m, price: String(m.price_kobo / 100), stock_item_id: m.stock_item_id || '' }; },
    async saveMenu() {
      const m = this.om;
      const body = { id: m.id, outlet_id: Number(m.outlet_id), name: m.name, category: m.category, price_kobo: toKobo(m.price),
        kitchen: m.kitchen, stock_item_id: m.stock_item_id ? Number(m.stock_item_id) : null, stock_qty: Number(m.stock_qty) || 1, active: m.active };
      const ok = await this.run(() => this.api('POST', '/menu', body), 'Menu item saved');
      if (ok) this.loadSetup();
    },
    outletName(id) { return (this.outlets.find(o => o.id == id) || {}).name || ''; },
    stockName(id) { return (this.stock.find(s => s.id == id) || {}).name || ''; },

    // ---- bar & restaurant ----
    async loadPos() {
      this.outlets = ((await this.run(() => this.api('GET', '/outlets'))) || []).filter(o => o.active);
      if (!this.outlet || !this.outlets.find(o => o.id === this.outlet.id)) this.outlet = this.outlets[0] || null;
      if (!this.outlet) return;
      this.menu = (await this.run(() => this.api('GET', '/menu?outlet_id=' + this.outlet.id))) || [];
      this.orders = (await this.run(() => this.api('GET', '/orders/open?outlet_id=' + this.outlet.id))) || [];
      this.closed = (await this.run(() => this.api('GET', '/orders/closed?outlet_id=' + this.outlet.id))) || [];
      if (this.order) this.order = this.orders.find(o => o.ref === this.order.ref) || null;
    },
    pickOutlet(o) { this.outlet = o; this.order = null; this.cat = ''; this.loadPos(); },
    cats() { return [...new Set(this.menu.map(m => m.category || 'Other'))]; },
    shownMenu() { return this.menu.filter(m => !this.cat || (m.category || 'Other') === this.cat); },
    async newOrder() {
      const o = await this.run(() => this.api('POST', '/orders', { outlet_id: this.outlet.id, label: this.newLabel }));
      if (o) { this.newLabel = ''; this.order = o; this.orders.push(o); }
    },
    async addItem(m) {
      if (!this.order) { await this.newOrder(); if (!this.order) return; }
      const o = await this.run(() => this.api('POST', `/orders/${this.order.ref}/items`, { menu_item_id: m.id, qty: 1 }));
      if (o) this.order = o;
    },
    liveLines() { return this.order ? this.order.lines.filter(l => !l.voided) : []; },
    async voidItem(l) {
      if (!confirm('Remove ' + l.qty + '× ' + l.name + '?')) return;
      const o = await this.run(() => this.api('POST', `/orders/${this.order.ref}/lines/${l.id}/void`, {}), 'Removed');
      if (o) this.order = o;
    },
    async payOrder(method) {
      const o = await this.run(() => this.api('POST', `/orders/${this.order.ref}/pay`, { method }), 'Paid ' + naira(this.order.total_kobo));
      if (o) { this.order = null; this.loadPos(); }
    },
    async startCharge() {
      this.inHouse = (await this.run(() => this.api('GET', '/in-house'))) || [];
      this.chargeRef = '';
    },
    async chargeOrder() {
      if (!this.chargeRef) return;
      const o = await this.run(() => this.api('POST', `/orders/${this.order.ref}/charge`, { booking_ref: this.chargeRef }), 'Charged to room');
      if (o) { this.order = null; this.inHouse = []; this.loadPos(); }
    },
    async voidOrder() {
      if (!confirm('Void the whole order? Stock is put back.')) return;
      const o = await this.run(() => this.api('POST', `/orders/${this.order.ref}/void`, {}), 'Order voided');
      if (o) { this.order = null; this.loadPos(); }
    },
    closedTotal() { return this.closed.filter(o => o.status !== 'void').reduce((a, o) => a + o.total_kobo, 0); },

    // ---- kitchen ----
    async loadKitchen(quiet) {
      if (this.view !== 'kitchen') { clearInterval(this.kitchenTimer); return; }
      try { this.tickets = await this.api('GET', '/kitchen'); } catch (e) { if (!quiet) this.toast(e.message, true); }
    },
    nextStep(s) { return { new: ['preparing', 'Start'], preparing: ['ready', 'Ready'], ready: ['served', 'Served'] }[s] || []; },
    async advance(l) {
      const [to] = this.nextStep(l.kitchen_status);
      if (!to) return;
      const ok = await this.run(() => this.api('POST', '/kitchen/lines/' + l.id, { status: to }));
      if (ok) this.loadKitchen(true);
    },
    minutesAgo(s) { return Math.max(0, Math.round((Date.now() - new Date(s)) / 60000)); },

    // ---- power ----
    async loadPower() {
      this.devices = (await this.run(() => this.api('GET', '/power'))) || [];
      if (!this.rooms.length) this.rooms = (await this.run(() => this.api('GET', '/rooms'))) || [];
    },
    newDevice() { this.pd = { id: 0, name: '', room_id: '', device_id: '', local_key: '', ip: '', version: '3.5', switch_dp: '1', auto: true }; },
    editDevice(d) { this.pd = { ...d, room_id: d.room_id || '', local_key: '' }; },
    async saveDevice() {
      const d = this.pd;
      const ok = await this.run(() => this.api('POST', '/power', { ...d, room_id: d.room_id ? Number(d.room_id) : null }), 'Device saved');
      if (ok) { this.pd = null; this.loadPower(); }
    },
    async switchDevice(d, on) {
      const ok = await this.run(() => this.api('POST', `/power/${d.id}/switch`, { on }), d.name + (on ? ' on' : ' off'));
      this.loadPower();
    },
    async checkDevice(d) {
      const r = await this.run(() => this.api('POST', `/power/${d.id}/check`, {}));
      if (r) this.toast(d.name + ' is ' + r.state);
      this.loadPower();
    },
    async importDevices(ev) {
      const file = ev && ev.target.files[0];
      const text = file ? await file.text() : this.importText;
      if (!text.trim()) return;
      const res = await fetch(BASE + '/power/import', { method: 'POST', headers: { Authorization: 'Bearer ' + this.token }, body: text });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) { this.toast(data.error || 'Import failed', true); return; }
      this.toast(data.added + ' added, ' + data.updated + ' updated');
      this.importText = ''; this.loadPower();
    },

    // ---- stock ----
    async loadStock() {
      this.stock = (await this.run(() => this.api('GET', '/stock'))) || [];
      this.si = { id: 0, name: '', unit: 'pcs', reorder_level: 0, cost: '', active: true };
    },
    async openItem(it) {
      this.item = it; this.mv = { kind: 'receive', qty: '', note: '' };
      this.moves = (await this.run(() => this.api('GET', `/stock/${it.id}/moves`))) || [];
    },
    async moveItem() {
      const it = await this.run(() => this.api('POST', `/stock/${this.item.id}/move`, { kind: this.mv.kind, qty: Number(this.mv.qty), note: this.mv.note }), 'Stock updated');
      if (it) { await this.loadStock(); this.openItem(it); }
    },
    async saveStockItem() {
      const s = this.si;
      const ok = await this.run(() => this.api('POST', '/stock', { id: s.id, name: s.name, unit: s.unit, reorder_level: Number(s.reorder_level) || 0,
        cost_kobo: toKobo(s.cost), active: s.active }), 'Item saved');
      if (ok) this.loadStock();
    },
    editStockItem(it) { this.item = null; this.si = { ...it, cost: String(it.cost_kobo / 100) }; },
    lowCount() { return this.stock.filter(s => s.low).length; },
    qty(n) { return Number.isInteger(n) ? String(n) : n.toFixed(2).replace(/0+$/, ''); },
    editType(t) { this.rt = { ...t, rate: String(t.rate_kobo / 100), weekend: t.weekend_rate_kobo ? String(t.weekend_rate_kobo / 100) : '' }; },
    async saveType() {
      const r = this.rt;
      const ok = await this.run(() => this.api('POST', '/room-types', { id: r.id, name: r.name, description: r.description,
        capacity: Number(r.capacity), rate_kobo: toKobo(r.rate), weekend_rate_kobo: toKobo(r.weekend), sell_online: r.sell_online }), 'Room type saved');
      if (ok) this.loadSetup();
    },
    editSeason(x) { this.se = { ...x, room_type_id: x.room_type_id || '', rate: x.rate_kobo ? String(x.rate_kobo / 100) : '' }; },
    async saveSeason() {
      const x = this.se;
      const ok = await this.run(() => this.api('POST', '/seasons', { id: x.id, name: x.name, start_date: x.start_date, end_date: x.end_date,
        room_type_id: x.room_type_id ? Number(x.room_type_id) : null, rate_kobo: toKobo(x.rate), adjust_pct: Number(x.adjust_pct) || 0, active: x.active }), 'Season saved');
      if (ok) this.loadSetup();
    },
    editTax(x) { this.tx = { ...x, pct: String(x.rate_bp / 100) }; },
    async saveTax() {
      const x = this.tx;
      const ok = await this.run(() => this.api('POST', '/taxes', { id: x.id, name: x.name, rate_bp: Math.round(parseFloat(x.pct) * 100) || 0,
        applies_to: x.applies_to, active: x.active, effective_from: x.effective_from }), 'Tax saved');
      if (ok) this.loadSetup();
    },
    typeName(id) { return (this.types.find(t => t.id == id) || {}).name || 'All room types'; },
    editRoom(r) { this.rm = { id: r.id, number: r.number, room_type_id: r.room_type_id, active: r.active }; },
    async saveRoom() {
      const r = this.rm;
      const ok = await this.run(() => this.api('POST', '/rooms', { id: r.id, number: r.number, room_type_id: Number(r.room_type_id), active: r.active }), 'Room saved');
      if (ok) this.loadSetup();
    },
    async addStaff() {
      const ok = await this.run(() => this.api('POST', '/staff', this.sf), 'Staff added');
      if (ok) this.loadSetup();
    },
    editStaff(s) { this.editing = { ...s, password: '' }; },
    async saveStaff() {
      const s = this.editing;
      const ok = await this.run(() => this.api('POST', '/staff/' + s.id, { full_name: s.full_name, role: s.role, active: s.active, password: s.password }), 'Staff updated');
      if (ok) { this.editing = null; this.loadSetup(); }
    },
    async loadBackup() {
      try { this.bk = await this.api('GET', '/backup'); } catch (e) { this.bk = { available: false, status: {} }; }
      this.bk.status = this.bk.status || {};
    },
    async backupNow(folder) {
      const r = await this.run(() => this.api('POST', '/backup', { folder }), 'Backup saved');
      if (r) this.bkLast = r.dir;
      this.loadBackup();
    },
    async toggleOnline(on) {
      const ok = await this.run(() => this.api('POST', '/settings/online-booking', { enabled: on }), on ? 'Online booking on' : 'Online booking off');
      if (ok) this.refreshStatus();
    },
  };
}
