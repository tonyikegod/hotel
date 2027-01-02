// Staff app. Served by the hotel server (works with no internet) and, for
// cloud-only hotels, by the VPS. All calls go to ./api/v1 next to this page.
const BASE = location.pathname.replace(/[^/]*$/, '') + 'api/v1';
const KEY = 'hms_token:' + BASE;

const naira = k => '₦' + ((k || 0) / 100).toLocaleString('en-NG', { minimumFractionDigits: (k % 100) ? 2 : 0, maximumFractionDigits: 2 });
const toKobo = v => Math.round(parseFloat(String(v ?? '').replace(/[, ₦]/g, '')) * 100) || 0;
// One set of date and time helpers for every screen (T53): dates read
// "Sun 13 Dec", times "2:57 pm", always in the hotel's time (Lagos).
const TZ = 'Africa/Lagos';
const dayFmt = new Intl.DateTimeFormat('en-GB', { weekday: 'short', day: 'numeric', month: 'short', timeZone: TZ });
const dayYearFmt = new Intl.DateTimeFormat('en-GB', { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric', timeZone: TZ });
const clockFmt = new Intl.DateTimeFormat('en-GB', { hour: 'numeric', minute: '2-digit', hour12: true, timeZone: TZ });
const isoDayFmt = new Intl.DateTimeFormat('en-CA', { year: 'numeric', month: '2-digit', day: '2-digit', timeZone: TZ });
// A stay date (YYYY-MM-DD) is a calendar day: read it at noon UTC, which is the same day in Lagos.
const asDate = s => !s ? null : new Date(/^\d{4}-\d{2}-\d{2}$/.test(s) ? s + 'T12:00:00Z' : s);
const lagosDay = d => isoDayFmt.format(d);
const fmtDate = s => {
  const d = asDate(s); if (!d || isNaN(d)) return s || '';
  return (lagosDay(d).slice(0, 4) === lagosDay(new Date()).slice(0, 4) ? dayFmt : dayYearFmt).format(d).replace(',', '');
};
const fmtClock = s => { const d = asDate(s); return d && !isNaN(d) ? clockFmt.format(d).replace(/\s/g, ' ').toLowerCase() : ''; };
// fmtTime: a moment. Today shows only the time; other days add the date.
const fmtTime = s => {
  if (/^\d{4}-\d{2}-\d{2}$/.test(s || '')) return fmtDate(s);
  const hm = /^(\d{1,2}):(\d{2})$/.exec(s || ''); // a time of day such as 14:00
  if (hm) return ((+hm[1] % 12) || 12) + ':' + hm[2] + (+hm[1] < 12 ? ' am' : ' pm');
  const d = asDate(s); if (!d || isNaN(d)) return s || '';
  return lagosDay(d) === lagosDay(new Date()) ? fmtClock(s) : fmtDate(s) + ', ' + fmtClock(s);
};
const addDays = (d, n) => { const x = new Date(d + 'T00:00:00Z'); x.setUTCDate(x.getUTCDate() + n); return x.toISOString().slice(0, 10); };
// Changes on their way, and those whose answer never came (see api).
const SENDING = new Map(), UNSURE = new Map();
const requestID = () => Array.from(crypto.getRandomValues(new Uint8Array(12)), b => b.toString(16).padStart(2, '0')).join('');
const label = s => (s || '').replace(/_/g, ' ');
const cap = s => s.charAt(0).toUpperCase() + s.slice(1);
const nights = (a, b) => Math.round((new Date(b) - new Date(a)) / 86400000);
const METHODS = { cash: 'Cash', pos: 'POS / card', transfer: 'Bank transfer', paystack: 'Paystack (online)', other: 'Other', room: 'Charged to room' };
const method = m => METHODS[m] || label(m);
// What guests see about a room type (T63): the same codes and words as
// internal/hotel/roomdetails.go (a Go test keeps them the same).
const ROOM_FEATURES = [['ac', 'Air conditioning'], ['wifi', 'Wi-Fi'], ['tv', 'TV'], ['fridge', 'Fridge'],
  ['bathroom', 'Own bathroom'], ['hot_water', 'Hot water'], ['desk', 'Work desk'], ['balcony', 'Balcony']];
const REPORTS = [['rooms', 'Rooms'], ['money', 'Money received'], ['sales', 'Bar & restaurant'], ['tax', 'Tax'], ['stock', 'Stock value'], ['sources', 'Booking sources'], ['profit', 'Profit']];
const BED_TYPES = [['single', 'Single bed'], ['double', 'Double bed'], ['queen', 'Queen bed'], ['king', 'King bed'], ['twin', 'Two single beds']];
const SOURCES = { online: 'Booked online', walk_in: 'Walk-in', reservation: 'Reserved at the desk', desk: 'Booked at the desk' };

// ---- charts: plain SVG built as text, no chart library ----
// Every value drawn here is a number or a date we made, and still escaped.
const esc = s => String(s).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]);
const shortDate = s => new Date(s + 'T00:00:00').toLocaleDateString('en-GB', { day: 'numeric', month: 'short' });
const compactNaira = k => {
  const n = k / 100;
  if (n >= 1e6) return '₦' + +(n / 1e6).toFixed(1) + 'M';
  if (n >= 1e4) return '₦' + Math.round(n / 1e3) + 'K';
  if (n >= 1e3) return '₦' + +(n / 1e3).toFixed(1) + 'K';
  return '₦' + Math.round(n);
};
// Round steps (1, 2, 2.5 or 5 × a power of ten), about three of them, with
// the top line just at or above the largest value.
const niceTicks = max => {
  if (max <= 0) max = 10000;
  const v = max / 3, p = Math.pow(10, Math.floor(Math.log10(v)));
  const step = [1, 2, 2.5, 5, 10].map(m => m * p).find(s => s >= v);
  const top = Math.ceil(max / step) * step, out = [];
  for (let t = 0; t <= top + step / 2; t += step) out.push(t);
  return { top, ticks: out };
};
const CH = { h: 176, l: 52, r: 12, t: 12, b: 24 };
const frame = (w, n) => {
  const pw = Math.max(w - CH.l - CH.r, 40);
  return { pw, ph: CH.h - CH.t - CH.b, slot: pw / Math.max(n, 1), base: CH.h - CH.b };
};
const axis = (f, ticks, days) => {
  let s = '';
  for (const [lab, y] of ticks) {
    s += `<line class="grid" x1="${CH.l}" x2="${CH.l + f.pw}" y1="${y}" y2="${y}"/>` +
      `<text x="${CH.l - 8}" y="${y + 4}" text-anchor="end">${esc(lab)}</text>`;
  }
  const n = days.length, idx = n > 2 ? [0, Math.floor((n - 1) / 2), n - 1] : days.map((_, i) => i);
  for (const i of idx) {
    const anchor = i === 0 ? 'start' : i === n - 1 ? 'end' : 'middle';
    const x = anchor === 'start' ? CH.l : anchor === 'end' ? CH.l + f.pw : CH.l + f.slot * (i + .5);
    s += `<text x="${x}" y="${CH.h - 6}" text-anchor="${anchor}">${esc(shortDate(days[i].date))}</text>`;
  }
  return s;
};
// Columns with a 4px rounded top, square at the baseline, at most 24px wide.
function columnChart(days, w, hi) {
  if (!days || !days.length || !w) return '';
  const f = frame(w, days.length), { top: max, ticks } = niceTicks(Math.max(...days.map(d => d.revenue_kobo)));
  const y = v => f.base - v / max * f.ph;
  let s = axis(f, ticks.map(t => [compactNaira(t), y(t)]), days);
  const bw = Math.min(24, Math.max(f.slot - 2, 1));
  days.forEach((d, i) => {
    const h = d.revenue_kobo / max * f.ph;
    if (h <= 0) return;
    const x = CH.l + f.slot * i + (f.slot - bw) / 2, top = f.base - h, r = Math.min(4, h, bw / 2);
    s += `<path class="bar${i === hi ? ' hi' : ''}" d="M${x},${f.base}V${top + r}Q${x},${top} ${x + r},${top}H${x + bw - r}Q${x + bw},${top} ${x + bw},${top + r}V${f.base}Z"/>`;
  });
  return `<svg width="${w}" height="${CH.h}" aria-hidden="true">${s}</svg>`;
}
// A 2px line with a 10% wash, 0–100%, a crosshair on the hovered day.
function lineChart(days, w, hi) {
  if (!days || !days.length || !w) return '';
  const f = frame(w, days.length), y = v => f.base - v / 100 * f.ph, x = i => CH.l + f.slot * (i + .5);
  let s = axis(f, [['0%', y(0)], ['50%', y(50)], ['100%', y(100)]], days);
  const pts = days.map((d, i) => `${x(i).toFixed(1)},${y(d.occupancy_pct).toFixed(1)}`);
  s += `<path class="area" d="M${pts.join('L')}L${x(days.length - 1)},${f.base}L${x(0)},${f.base}Z"/>`;
  s += `<path class="ln" d="M${pts.join('L')}"/>`;
  const last = days.length - 1, at = hi >= 0 ? hi : last;
  if (hi >= 0) s += `<line class="cross" x1="${x(hi)}" x2="${x(hi)}" y1="${CH.t}" y2="${f.base}"/>`;
  s += `<circle class="dot" cx="${x(at)}" cy="${y(days[at].occupancy_pct)}" r="4"/>`;
  if (hi < 0) s += `<text class="end" x="${x(last)}" y="${Math.max(y(days[last].occupancy_pct) - 10, CH.t + 4)}" text-anchor="end">${esc(days[last].occupancy_pct + '%')}</text>`;
  return `<svg width="${w}" height="${CH.h}" aria-hidden="true">${s}</svg>`;
}
// The day under the pointer, snapped to the nearest column.
const chartIndex = (e, el, n, w) => {
  const x = e.clientX - el.getBoundingClientRect().left, slot = frame(w, n).slot;
  return Math.min(n - 1, Math.max(0, Math.floor((x - CH.l) / slot)));
};
const tipX = (n, w, i) => Math.min(Math.max(CH.l + frame(w, n).slot * (i + .5), 80), w - 80);

function app() {
  return {
    token: localStorage.getItem(KEY) || '',
    me: null, hotel: '', today: '', status: {},
    drawer: false, view: '', param: '', busy: false, error: '', toasts: [],
    theme: localStorage.getItem('hms_theme') || (window.matchMedia && matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'),
    login: { username: '', password: '' }, signing: '', seePw: false,
    pw: null,
    chg: null, cor: null, corForm: null, cxl: null, profile: null, pf: null,
    dc: null, dcPick: {}, dcSet: { auto: false, time: '02:00', no_show_unpaid: true }, dcToday: null,
    guestList: [], gq: '', guest: null, ge: null, mergeQ: '', mergeHits: [], nbMatches: [], nbGuest: null,
    invs: null, invsForm: null, bookingInvoices: [], billTo: '', showBillTo: false,
    invoices: [], invf: { from: '', to: '', status: '' }, lastReceipt: null,
    cal: null, calFrom: '', calDays: 14, calByRoom: {}, calDates: [], calFree: [], calBg: '',

    dash: null, pc: null,
    board: [], tile: null, hkNote: '',
    bookings: [], bf: { from: '', to: '', status: '', q: '' }, bkFar: null, bkPage: 1, auditFar: null, auditPage: 1, auditQ: '',
    folio: null, line: { kind: 'payment', method: 'cash', amount: '', description: '', reference: '' },
    cancelReason: '',
    nb: null, freeRooms: [], types: [],
    rp: { custom: false, month: '', from: '', to: '' }, rtab: 'rooms', rdata: {}, rgen: 0, trend: null, trendSrc: null,
    tab: 'types', rooms: [], staff: [], audit: [], unreachable: false, startError: '', retryIn: 10, retryTimer: null, lost: false,
    welcome: { hotel: '', logo: false }, BASE,
    rt: {}, rm: {}, sf: {}, editing: null,

    outlets: [], outlet: null, menu: [], cat: '', orders: [], closed: [], order: null, newLabel: '', inHouse: [], chargeRef: '',
    kTab:'live', kDate:'', kStats:[], tickets: [], printerIP:'', printerOutlet:0,
    async printerConfig(id,save=false) {
      const p=await this.run(()=>this.api(save?'POST':'GET','/kitchen/printer/'+id,save?{ip:this.printerIP}:undefined),save?'Printer updated':'');
      if(p){this.printerIP=p.ip;this.printerOutlet=id;}
    },
    kitchenTab(t) {
      this.kTab=t; this.tickets=[]; this.kLoaded=false; this.kDate ||= this.today; this.loadKitchen();
    }, kitchenTimer: null, kLoaded: false, kErr: '', kAt: '', kPending: {},
    stock: [], item: null, moves: [], mv: { kind: 'receive', qty: '', note: '' }, si: {},
    om: {}, ol: { id: 0, name: '', active: true }, allMenu: [],
    seasons: [], taxes: [], se: {}, tx: {}, quote: null,
    devices: [], pd: null, importText: '',
    bk: { available: false, status: {} }, bkFolder: '', bkLast: '',
    rs: null, reg: null, regView: null, regReq: [], rg: { from: '', to: '', night: '' }, registerList: [], printing: null,

    ...groupsPage(), // groups.js: group and multi-room bookings
    ...expensesPage(), ...companyDesk(), // expenses.js: expenses and the profit view
    // Accounts (T133) brings its own script and styles the first time it is
    // opened, so staff who never see it don't download them. They carry the
    // same fingerprint as app.js, so the offline copy has them too.
    // The booking page's photos and rules (T63) come the same way: content.js
    // content.css and content.html only when the screen is first opened.
    ctReady: false, ctPage: '',
    async loadContent() {
      const v = new URL(document.querySelector('script[src*="app.js"]').src).search;
      const add = (tag, set) => new Promise((ok, no) => { const el = Object.assign(document.createElement(tag), set, { onload: ok, onerror: no }); document.head.append(el); });
      try {
        await Promise.all([add('script', { src: 'content.js' + v }), add('link', { rel: 'stylesheet', href: 'content.css' + v }),
          fetch('content.html' + v).then(r => { if (!r.ok) throw r; return r.text(); }).then(t => { this.ctPage = t; })]);
      }
      catch { this.toast('The booking page screen could not open. Check the connection to the hotel server, then try again.', true); return; }
      Object.assign(this, contentPage()); // its own loadContent replaces this one
      this.ctReady = true;
      return this.loadContent();
    },
    // Guests' requests for help (T190), the same way: guesthelp.js and .html.
    ghReady: false, ghPage: '', ghAssetLoading: false, ghAssetError: '',
    async loadGuestHelp() {
      if (this.ghAssetLoading) return;
      this.ghAssetLoading = true; this.ghAssetError = '';
      const v = new URL(document.querySelector('script[src*="app.js"]').src).search;
      try {
        // A retry after one asset succeeds must not evaluate the script twice.
        const script = typeof guestHelpPage === 'function' ? Promise.resolve() : new Promise((ok, no) => {
          const el = Object.assign(document.createElement('script'), { src: 'guesthelp.js' + v, onload: ok, onerror: () => { el.remove(); no(new Error('Script failed')); } });
          document.head.append(el);
        });
        const html = this.ghPage ? Promise.resolve() : fetch('guesthelp.html' + v).then(r => { if (!r.ok) throw r; return r.text(); }).then(t => { this.ghPage = t; });
        const results = await Promise.allSettled([script, html]);
        if (results.some(r => r.status === 'rejected')) throw new Error('Guest help assets failed');
        Object.assign(this, guestHelpPage());
        this.ghReady = true;
        if (this.me && this.view === 'guesthelp') return this.loadGuestHelp();
      } catch { this.ghAssetError = 'Guest help could not open. Check the connection to the hotel server, then try again.'; }
      finally { this.ghAssetLoading = false; }
    },
    // Room power (#272), the same way: power2.js, power.css and power.html.
    pwReady: false, pwPage: '', pwTimer: null,
    async loadPowerAll() {
      const v = new URL(document.querySelector('script[src*="app.js"]').src).search;
      const add = (tag, set) => new Promise((ok, no) => { const el = Object.assign(document.createElement(tag), set, { onload: ok, onerror: no }); document.head.append(el); });
      try {
        await Promise.all([typeof powerPage === 'function' || add('script', { src: 'power2.js' + v }), add('link', { rel: 'stylesheet', href: 'power.css' + v }),
          fetch('power.html' + v).then(r => { if (!r.ok) throw r; return r.text(); }).then(t => { this.pwPage = t; })]);
      } catch { this.toast('Room power could not open. Check the connection to the hotel server, then try again.', true); return; }
      if (!this.pwReady) Object.assign(this, powerPage()); // its own loadPowerAll replaces this one
      this.pwReady = true;
      if (this.view === 'power') return this.loadPowerAll();
    },
    acReady: false, acPage: '',
    async loadAccounts() {
      const v = new URL(document.querySelector('script[src*="app.js"]').src).search;
      const add = (tag, set) => new Promise((ok, no) => { const el = Object.assign(document.createElement(tag), set, { onload: ok, onerror: no }); document.head.append(el); });
      try {
        await Promise.all([add('script', { src: 'accounts.js' + v }), add('link', { rel: 'stylesheet', href: 'accounts.css' + v }),
          fetch('accounts.html' + v).then(r => { if (!r.ok) throw r; return r.text(); }).then(t => { this.acPage = t; })]);
      } catch { this.toast('Accounts could not open. Check the connection to the hotel server, then try again.', true); return; }
      Object.assign(this, accountsPage()); // its own loadAccounts replaces this one
      this.acReady = true;
      return this.loadAccounts();
    },
    ...housekeepingPage(), // housekeeping.js: housekeeping tasks, inspection and supplies (T18)
    ...maintenancePage(), // maintenance.js: maintenance requests (T19)
    ...notificationsPage(), // notifications.js: the bell (T27)
    ...rolesPage(), // roles.js: roles, permissions and supervisor approval (T15)
    ...shiftsPage(), // shifts.js: cash shifts and the cashier close-out (T16)
    ...posExtrasPage(), // pos_extras.js: tables, holds, splits, discounts (T22)
    ...pagerPage(), // pager.js: page numbers for every list
    ...roomReady(), // roomready.js: a room that isn't clean yet (T102)
    ...dashPage(), // dash.js: the four dashboards, guest bills and receipts (T87)
    ...deskPage(), // desk.js: one box for everything, rooms that act, what is next (T186)
    ...shellPage(), // shell.js: menu, home tiles, search, dialogs, paging (T53)
    trimQty,
    naira, fmtDate, fmtTime, fmtClock, label, nights, method, addDaysJS: addDays, ROOM_FEATURES, BED_TYPES, REPORTS,
    columnChart, lineChart, chartIndex, tipX, SOURCES,

    // Telegram opens the same authenticated app. Only known destinations
    // survive sign-in. route() still checks the staff member's permissions.
    deskTarget: '',
    async init() {
      const target = new URLSearchParams(location.search).get('desk');
      const allowed = ['home', 'setup/staff', 'setup/roles', 'setup/rooms', 'rooms', 'bookings', 'hk', 'stock', 'kitchen', 'pos', 'expenses', 'maintenance', 'bills', 'calendar', 'close', 'power', 'reports'];
      if (allowed.includes(target)) {
        this.deskTarget = '#/' + target;
        history.replaceState(null, '', location.pathname + this.deskTarget);
      }
      document.documentElement.dataset.theme = this.theme;
      // T65: the sign-in screen shows whose hotel this is
      fetch(BASE + '/welcome').then(r => r.json()).then(w => { this.welcome = w; if (w.hotel && !this.me) document.title = w.hotel + ' · Staff'; }).catch(() => {});
      // Signing in opens the screen itself, and the new address asks for it
      // again a moment later: once is enough.
      window.addEventListener('hashchange', () => { if (location.hash !== this.opened) this.route(); this.opened = null; });
      window.addEventListener('afterprint', () => {
        document.body.classList.remove('printing-doc');
        const st = document.getElementById('page-size');
        if (st) st.textContent = '';
        this.printing = null;
      });
      if (this.token) await this.loadMe();
      this.route();
      this.shellInit();
      setInterval(() => { if (this.me) this.refreshStatus(); }, 15000);
    },

    // Every change goes out with a number, so it is saved once (T106). The same
    // change pressed again while the first is on its way shares its answer. If
    // no answer came (weak Wi-Fi), the next press repeats the number: when the
    // first did arrive, the hotel server answers it without saving again.
    async api(method, path, body) {
      if (method === 'GET') return this.send(method, path, body);
      const key = method + ' ' + path + ' ' + JSON.stringify(body || {});
      if (SENDING.has(key)) return SENDING.get(key);
      const old = UNSURE.get(key), id = old && Date.now() - old.at < 120000 ? old.id : requestID();
      UNSURE.delete(key);
      const going = this.send(method, path, body, id);
      SENDING.set(key, going);
      try { return await going; }
      catch (e) { if (e.network || e.status >= 500) UNSURE.set(key, { id, at: Date.now() }); throw e; }
      finally { SENDING.delete(key); }
    },
    async send(method, path, body, id) {
      const headers = { 'Content-Type': 'application/json' };
      if (id) headers['X-Request-Id'] = id;
      if (this.token) headers.Authorization = 'Bearer ' + this.token;
      let res;
      try {
        res = await fetch(BASE + path, { method, headers, body: body ? JSON.stringify(body) : undefined });
      } catch (e) {
        const err = new Error("Can't reach " + this.serverName() + '. ' + this.lostHelp());
        err.network = true; throw err;
      }
      const data = await res.json().catch(() => ({}));
      if (res.status === 401 && path !== '/auth/login') { this.logout(); throw new Error('Please log in again'); }
      if (res.status === 403 && data.code === 'password_change_required') this.loadMe();
      if (res.status === 403 && data.code === 'no_permission') this.refreshStatus(); // perhaps just taken away: the screen follows
      // A void or discount over the hotel's limit: ask for a supervisor's
      // PIN on this screen and send the same request again with it.
      if (res.status === 403 && (data.code === 'approval_required' || data.code === 'approval_refused') && method !== 'GET') {
        const ap = await this.askApproval(data.error);
        if (ap) return this.api(method, path, Object.assign({}, body || {}, { approval: ap }));
      }
      if (!res.ok) { const e = new Error(data.error || ('Error ' + res.status)); e.code = data.code; e.status = res.status; throw e; }
      return data;
    },
    // toast: a short message. undo, if given, adds an Undo button.
    toast(msg, bad, undo) {
      const same = this.toasts[this.toasts.length - 1];
      if (same && same.msg === msg && !undo && Date.now() - same.at < 1500) return; // a second press of the same button
      const t = { id: Math.random(), msg, bad, undo, at: Date.now() };
      this.toasts.push(t);
      setTimeout(() => { this.toasts = this.toasts.filter(x => x.id !== t.id); }, undo ? 8000 : bad ? 6000 : 3500);
    },
    toastUndo(t) { this.toasts = this.toasts.filter(x => x.id !== t.id); t.undo(); },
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
    async downloadHotel() {
      this.busy=true;
      try {
        const target=window.showSaveFilePicker ? await window.showSaveFilePicker({suggestedName:'hotel.zip'}) : null;
        const response=await fetch(BASE+'/export.zip',{headers:{Authorization:'Bearer '+this.token}});
        if (!response.ok) throw new Error();
        if (target) await response.body.pipeTo(await target.createWritable());
        else {
          const a=document.createElement('a');
          a.href=URL.createObjectURL(await response.blob());
          a.download='hotel.zip'; a.click(); setTimeout(()=>URL.revokeObjectURL(a.href),60000);
        }
      } catch (e) { if(e.name!=='AbortError') this.toast('Download failed. Check your connection and access.',true); }
      finally { this.busy=false; }
    },
    async doLogin() {
      if (this.signing) return;
      this.error = ''; this.signing = 'asking';
      try {
        const r = await this.api('POST', '/auth/login', this.login);
        this.seePw = false; this.signing = 'in';
        if (!matchMedia('(prefers-reduced-motion:reduce)').matches) await new Promise(ok => setTimeout(ok, 220)); // the card goes up
        this.token = r.token; localStorage.setItem(KEY, r.token);
        this.login.password = '';
        await this.loadMe();
        location.hash = this.deskTarget || '#/' + this.home();
        if (!this.me?.must_change_password) this.deskTarget = '';
        this.opened = location.hash;
        this.route();
      } catch (e) { this.error = e.message; }
      this.signing = '';
    },
    logout() { if (this.ghReady) this.ghReset(); this.drawer = false; this.token = ''; this.me = null; localStorage.removeItem(KEY); },
    async loadMe() {
      try {
        const r = await this.api('GET', '/me');
        this.me = r.staff; this.hotel = r.hotel; this.today = r.today;
        document.title = r.hotel + ' · Staff';
        this.unreachable = false; this.lost = false; this.stopRetry();
        this.loadProfile();
        if (this.me.must_change_password) this.pw = { current: '', next: '', again: '', err: '' };
        this.refreshStatus();
      } catch (e) {
        // Signed in, but the hotel PC didn't answer: keep the sign-in, say so
        // and try again every 10 seconds (T62). A refused sign-in (401) has
        // already logged out, so the Sign in screen shows.
        if (this.token) { this.unreachable = e.network ? 'network' : 'error'; this.startError = e.message; this.startRetry(); }
      }
    },
    // Where the staff app comes from: the hotel computer, or (a hotel with
    // no hotel PC) ghms.ng over the internet.
    cloudMode() {
      if (this.status && this.status.mode) return this.status.mode === 'cloud';
      try { return localStorage.getItem('hms_mode') === 'cloud'; } catch (e) { return false; }
    },
    serverName(start) { return this.cloudMode() ? 'ghms.ng' : (start ? 'The' : 'the') + ' hotel computer'; },
    lostHelp() {
      return this.cloudMode() ? 'Check this device is connected to the internet.'
        : 'Check it is on and connected to the hotel network, and that this device is on the hotel Wi-Fi.';
    },
    startRetry() {
      if (this.retryTimer) return;
      this.retryIn = 10;
      this.retryTimer = setInterval(() => { if (--this.retryIn <= 0) this.retryNow(); }, 1000);
    },
    stopRetry() { clearInterval(this.retryTimer); this.retryTimer = null; },
    async retryNow() {
      this.retryIn = 10;
      this.busy = true;
      try { await this.loadMe(); } finally { this.busy = false; }
      if (this.me) this.route(); // back to the screen in the address (#/...)
    },
    async installUpdate() {
      if (!await this.confirmAsk('Restart the hotel server now?', { body: 'If an update is ready it is installed now. Everyone is logged out for a minute, even during a shift.', yes: 'Restart and update', danger: true })) return;
      const result = await this.run(() => this.api('POST','/computer/update',{}));
      if (result) this.toast(result.message);
    },
    // Every 15 seconds (and on Try again). Not reaching the hotel PC shows a
    // banner; the screen and anything typed stay as they are.
    async refreshStatus() {
      try {
        this.status = await this.api('GET', '/status'); this.lost = false;
        this.newPerms(this.status.perms);
        if (this.routeWaits && this.me) this.route();
        try { localStorage.setItem('hms_mode', this.status.mode || ''); } catch (e) { }
      }
      catch (e) { if (e.network) { this.lost = true; setTimeout(() => { if (this.lost && this.me) this.refreshStatus(); }, 10000); } }
    },
    // A permission given or taken away shows on a screen that is already open,
    // without signing in again. The hotel server checks each request anyway.
    newPerms(now) {
      if (!this.me || !now || JSON.stringify([...now].sort()) === JSON.stringify([...(this.me.perms || [])].sort())) return;
      this.me.perms = now;
      if (this.me.must_change_password) return;
      this.toast('An admin changed what you can do here');
      if (!this.mayOpen(this.view)) this.route();
    },
    // can: the screens for a built-in role (a hotel's own role uses the one it
    // is based on). has: one permission, for buttons that do something.
    can(...roles) { return !!this.me && roles.includes(this.me.base || this.me.role); },
    has(p) { return !!this.me && (this.me.perms || []).includes(p); },
    // The first screen, decided by permissions, never by role name. People
    // with one main job (cook, waiter, housekeeper, storekeeper) start on
    // it, so no job takes an extra tap; the rest get "What do you want to
    // do?" (shell.js). Home stays one tap away for everyone.
    home() {
      if (this.dashKind() || this.has('report.view')) return 'home';
      if (this.has('kitchen.work') && !this.has('pos.sell')) return 'kitchen';
      if (this.has('pos.sell')) return 'pos';
      if (this.has('housekeeping.work')) return 'hk';
      if (this.has('stock.manage')) return 'stock';
      return 'home';
    },
    // ---- routing: #/view/param ----
    route() {
      if (!this.me || this.me.must_change_password) return;
      const parts = location.hash.replace(/^#\/?/, '').split('/');
      this.routeWaits = false;
      this.view = parts[0] || this.home();
      this.param = decodeURIComponent(parts[1] || '');
      if (!this.mayOpen(this.view)) {
        // Some screens also depend on what this hotel has (room power, a hotel
        // PC). Opened or reloaded right there, wait until that is known.
        if (!this.statusKnown()) { this.routeWaits = true; return; }
        location.replace('#/' + this.home()); return;
      }
      this.tile = null; this.editing = null; this.chg = null; this.ge = null;
      this.load();
    },
    routeWaits: false,
    statusKnown() { return 'power_control' in this.status; },
    go(view, param) { location.hash = '#/' + view + (param ? '/' + encodeURIComponent(param) : ''); },
    async load() {
      clearInterval(this.kitchenTimer); clearInterval(this.homeTimer);
      switch (this.view) {
        case 'home':
          this.dashPageNo = 1;
          this.homeTimer = setInterval(() => { if (!document.hidden && !this.busy) this.loadHome(true); }, 60000); // only while it is on the screen
          return this.loadHome();
        case 'bills':
          if (this.param === 'find') this.$nextTick(() => { const el = document.getElementById('bill-q'); if (el) el.focus(); });
          return this.loadBills();
        case 'receipts': return this.loadPays();
        case 'pos': return this.loadPos();
        case 'kitchen':
          if (!this.has('kitchen.work')) this.kTab=this.has('roomservice.dispatch')?'service':'report';
          this.loadKitchen();
          this.kitchenTimer = setInterval(() => this.loadKitchen(true), 5000);
          return;
        case 'stock': return this.loadStock();
        case 'power': return this.loadPowerAll();
        case 'computer':
          this.pc = null;
          this.pc = await this.run(() => this.api('GET', '/computer'));
          return;
        case 'today': {
          const [d, dc, board] = await Promise.all([this.run(() => this.api('GET', '/today')), this.api('GET', '/day-close').catch(() => null),
            this.has('rooms.view') ? this.api('GET', '/board').catch(() => []) : []]);
          this.dash = d; this.dcToday = dc; this.board = board;
          if (this.param) this.$nextTick(() => { const el = document.getElementById(this.param); if (el) el.scrollIntoView({ block: 'start' }); });
          break;
        }
        case 'close': return this.loadDayClose();
        case 'parking': return this.loadCars();
        case 'rooms': {
          this.board = (await this.run(() => this.api('GET', '/board'))) || [];
          const r = this.param && this.board.find(x => x.number === this.param); // #/rooms/104 opens that room
          if (r) this.openTile(r);
          this.loadOwes();
          this.homeTimer = setInterval(() => this.boardTick(), 30000);
          break;
        }
        case 'bookings': return this.loadBookings();
        case 'booking': return this.loadFolio();
        case 'register': return this.loadRegister();
        case 'calendar': return this.loadCalendar();
        case 'invoices': return this.loadInvoices();
        case 'guests': return this.loadGuests();
        case 'guest': return this.loadGuest();
        case 'new': return this.prepNew();
        case 'groups': return this.loadGroups();
        case 'group': return this.loadGroup();
        case 'reports': return this.loadReport();
        case 'shifts': return this.loadShifts();
        case 'expenses': return this.loadExpenses();
        case 'accounts': return this.loadAccounts();
        case 'hk': return this.loadHK();
        case 'maintenance': return this.loadMaintenance();
        case 'setup': return this.loadSetup();
        case 'content': return this.loadContent();
        case 'guesthelp': return this.loadGuestHelp();
        case 'audit': await this.loadAudit(); break;
      }
    },

    // ---- front desk actions ----
    async act(ref, action, body) {
      if (action === 'check-in') return this.checkIn(ref);
      const b = await this.run(() => this.api('POST', `/bookings/${ref}/${action}`, body || {}), label(action) + ' done');
      if (b) { this.refreshStatus(); this.load(); }
      return b;
    },
    // Check-in opens the registration card when the hotel's required fields are
    // empty, and asks what to do when the room isn't clean yet (T102).
    async checkIn(ref) {
      try {
        const b = await this.sendRoom(`/bookings/${ref}/check-in`, {}, { wait: 'The guest will wait' }, 'registration_incomplete');
        if (b === 'wait') return this.guestWaits(ref);
        if (b === 'room') { await this.changeRoomOf(ref); return null; }
        if (b) { this.toast('Checked in'); this.refreshStatus(); this.load(); }
        return b;
      } catch (e) { // the registration card lists what is missing, so no toast
        await this.openReg(ref, true);
        return null;
      }
    },
    async changeRoomOf(ref) {
      if (!this.folio || this.folio.booking.ref !== ref || this.view !== 'booking') {
        this.go('booking', ref);
        for (let i = 0; i < 50 && !(this.folio && this.folio.booking.ref === ref); i++) await new Promise(r => setTimeout(r, 100));
        if (!this.folio || this.folio.booking.ref !== ref) return;
      }
      await this.openChange();
    },
    async checkOut(f) {
      if (f.balance_kobo > 0) {
        if (!this.has('booking.checkout_owing')) { this.toast('Guest still owes ' + naira(f.balance_kobo) + '. Take payment first.', true); return; }
        if (!await this.confirmAsk('Check out room ' + f.booking.room_number + ' while ' + naira(f.balance_kobo) + ' is still owed?', { body: f.booking.guest.name + ' has not paid the whole bill. The amount stays on the bill.', yes: 'Check out anyway', danger: true })) return;
        return this.act(f.booking.ref, 'check-out', { force: true });
      }
      return this.act(f.booking.ref, 'check-out');
    },

    // ---- room board ----
    cars: [], car: {plate:'',vehicle:'',ref:'',visitor:''}, carQuery:'', carAll: false, roomNotes:[], roomNote:'',
    async loadCars() {
      await this.farList('cars', '/parking?q=' + encodeURIComponent(this.carQuery) + (this.carAll ? '&all=1' : ''), v => { this.cars = v; });
    },
    async logCar(id) {
      if (await this.run(() => this.api('POST', id ? '/parking/'+id+'/leave' : '/parking', id ? {} : this.car), 'Parking register updated')) {
        this.car = {plate:'',vehicle:'',ref:'',visitor:''}; this.carQuery=''; this.loadCars();
      }
    },
    async setDND() {
      if (await this.run(() => this.api('POST','/rooms/'+this.tile.id+'/dnd',{dnd:!this.tile.dnd}))) {this.tile=null; this.load();}
    },
    async notesFor(id,save) {
      const rows = await this.run(() => this.api(save?'POST':'GET','/rooms/'+id+'/notes',save?{note:this.roomNote}:undefined));
      if (this.tile?.id===id && rows) { this.roomNotes=rows; this.roomNote=''; }
    },
    openTile(t) { this.tile = t; this.roomNotes=[]; this.roomNote=''; this.notesFor(t.id,false); this.hkNote = t.hk_note || ''; },
    async setHK(status) {
      const ok = await this.run(() => this.api('POST', `/rooms/${this.tile.id}/housekeeping`, { status, note: this.hkNote }), 'Room ' + this.tile.number + ' is ' + label(status));
      if (ok) { this.tile = null; this.load(); }
    },
    roomShow: '', roomQuery: '', homeTimer: null, paidNow: null,
    roomFilters() {
      const b = this.board, n = k => b.filter(r => this.roomIs(r, k)).length;
      return [['', 'All', b.length], ['ready', 'Ready', n('ready')], ['in', 'Guest in', n('in')], ...(n('owe') ? [['owe', 'Owes money', n('owe')]] : []), ['clean', 'To clean', n('clean')], ['ooo', 'Out of order', n('ooo')], ...(n('dnd') ? [['dnd', 'Do not disturb', n('dnd')]] : [])];
    },
    roomIs(r, k) {
      if (k === 'ready') return ['vacant', 'arriving'].includes(r.state) && ['clean', 'inspected'].includes(r.hk_status);
      if (k === 'in') return !!r.current;
      if (k === 'owe') return !!(r.current && this.owes[r.current.ref] > 0);
      if (k === 'clean') return ['dirty', 'cleaning'].includes(r.hk_status);
      if (k === 'ooo') return r.state === 'out_of_order';
      if (k === 'dnd') return !!r.dnd;
      return true;
    },
    roomsShown() {
      const q = this.roomQuery.trim().toLowerCase();
      return this.board.filter(r => this.roomIs(r, this.roomShow) && (!q || [r.number, r.type_name].some(v => String(v || '').toLowerCase().includes(q))));
    },
    // Two separate facts about a room: who is in it, and whether it is clean.
    roomState(r) { return { vacant: 'Empty', occupied: 'Guest in', due_out: 'Leaving today', arriving: 'Arriving today', out_of_order: 'Out of order', blocked: 'Blocked' }[r.state] || label(r.state); },
    hkRoom(s) { return { clean: 'Clean', dirty: 'To clean', cleaning: 'Cleaning', inspected: 'Inspected', out_of_order: 'Out of order' }[s] || label(s); },

    // ---- bookings ----
    canScanBooking: !!window.BarcodeDetector && !!window.createImageBitmap,
    async scanBooking(input) {
      const photo = input.files[0];
      if (!photo) return;
      input.value = '';
      let image;
      try {
        image = await createImageBitmap(photo);
        const codes = await new BarcodeDetector({formats:['qr_code']}).detect(image);
        const result = codes.find(x => /^(BK|GR)-[A-Z0-9]{6}$/.test(x.rawValue));
        if (!result) throw new Error();
        this.bf.q = result.rawValue;
        await this.loadBookings();
      } catch {
        this.toast('Could not scan. Type the booking code instead.', true);
      } finally { image?.close(); }
    },
    // The whole activity log, a page at a time (T95): the old list stopped at
    // the newest 300 entries.
    async loadAudit() {
      const q = new URLSearchParams({ page: this.auditPage, size: this.pageSize(), q: this.auditQ.trim() });
      const pg = await this.run(() => this.api('GET', '/audit?' + q));
      if (!pg) return;
      this.audit = pg.items;
      this.auditFar = { page: pg.page, total: pg.total, size: pg.size, go: p => { this.auditPage = p; this.loadAudit(); } };
    },
    async loadBookings() {
      if (!this.bf.from) { this.bf.from = addDays(this.today, -7); this.bf.to = addDays(this.today, 30); }
      if (this.bf.q.trim().length >= 2) {
        this.bkFar = null;
        this.bookings = (await this.run(() => this.api('GET', '/bookings/search?q=' + encodeURIComponent(this.bf.q)))) || [];
        return;
      }
      // One page from the server, with the total: every booking in the dates
      // can be reached, not only the newest 1,000 (T95).
      const q = new URLSearchParams({ from: this.bf.from, to: this.bf.to, status: this.bf.status, page: this.bkPage, size: this.pageSize() });
      const pg = await this.run(() => this.api('GET', '/bookings?' + q));
      if (!pg) return;
      this.bookings = pg.items;
      this.bkFar = { page: pg.page, total: pg.total, size: pg.size, go: p => { this.bkPage = p; this.loadBookings(); } };
    },
    async loadFolio() {
      this.regView = null; this.coOn = false;
      this.folio = await this.run(() => this.api('GET', '/bookings/' + this.param));
      if (this.folio) { this.loadRegSetup(); this.regView = await this.api('GET', `/bookings/${this.param}/registration`).catch(() => null); }
      if (!this.cor) this.loadCheckoutRules();
      if (this.folio && this.has('invoice.manage')) this.bookingInvoices = (await this.api('GET', '/invoices?booking=' + this.param).catch(() => [])) || [];
      this.line = { kind: 'payment', method: 'cash', amount: '', description: '', reference: '' };
      if (this.folio && this.folio.balance_kobo > 0) this.line.amount = String(this.folio.balance_kobo / 100);
    },
    // The bill's button says exactly what will happen.
    lineButton() {
      const l = this.line, amt = naira(toKobo(l.amount)), how = { cash: ' cash', pos: ' by POS', transfer: ' by transfer', other: '' }[l.method] || '';
      return { payment: 'Take ' + amt + how, charge: 'Add ' + amt + ' to the bill', discount: 'Give ' + amt + ' discount', refund: 'Refund ' + amt + how }[l.kind];
    },
    // On the last day, a payment that clears the bill can check the guest out in the same tap.
    canPayOut() {
      const f = this.folio, l = this.line;
      return !!f && f.booking.status === 'checked_in' && f.booking.check_out <= this.today && l.kind === 'payment' &&
        f.balance_kobo > 0 && toKobo(l.amount) >= f.balance_kobo && this.has('booking.manage');
    },
    async payAndCheckOut() {
      if (!await this.addLine()) return;
      if (this.folio.balance_kobo <= 0) await this.checkOut(this.folio);
    },
    // T73: an online booking whose guest is paying into the hotel's account
    waitingTransfer() { const b = this.folio && this.folio.booking; return !!b && b.status === 'hold' && (b.payment_ref || '').startsWith('TRF-BK-'); },
    async transferReceived() {
      const kobo = toKobo(this.line.amount), b = this.folio.booking;
      if (!await this.confirmAsk('Has ' + naira(kobo) + ' reached the hotel\'s account?', { body: b.guest.name + ' · ' + b.ref + '. This confirms the booking and texts the guest.', yes: 'Yes, it has arrived' })) return;
      const f = await this.run(() => this.api('POST', `/bookings/${this.param}/transfer-received`, { amount_kobo: kobo }), 'Booking confirmed');
      if (f) this.folio = f;
    },
    async addLine() {
      const l = this.line;
      if ((l.kind === 'refund' || l.kind === 'discount') && !await this.confirmAsk(
        (l.kind === 'refund' ? 'Refund ' : 'Give a discount of ') + naira(toKobo(l.amount)) + ' to room ' + this.folio.booking.room_number + '?',
        { body: this.folio.booking.guest.name + (l.description ? ' · ' + l.description : ''), yes: l.kind === 'refund' ? 'Refund ' + naira(toKobo(l.amount)) : 'Give discount' })) return false;
      // One tap, one id: if the answer is lost and the person taps again, the
      // same id goes out and nothing is recorded twice. A changed amount, way
      // of paying or slip number is a new payment, with a new id.
      const what = [this.param, l.kind, toKobo(l.amount), l.method, l.reference, l.description].join('|');
      if (!this.lineTry || this.lineTry.what !== what) this.lineTry = { what, id: this.tap() };
      const body = { kind: l.kind, amount_kobo: toKobo(l.amount), description: l.description, reference: l.reference, request_id: this.lineTry.id };
      if (l.kind === 'payment' || l.kind === 'refund') body.method = l.method;
      const f = await this.run(() => this.api('POST', `/bookings/${this.param}/folio`, body));
      if (!f) return false;
      this.lineTry = null;
      if (f.repeated) this.toast(l.reference ? 'Nothing added: a payment with slip number ' + l.reference + ' is already on this bill.' : 'It was already saved the first time, so it was not added again.');
      else this.toast({ payment: 'Payment of ', charge: 'Charge of ', discount: 'Discount of ', refund: 'Refund of ' }[l.kind] + naira(body.amount_kobo) + ' added to the bill');
      if (l.kind === 'payment') {
        const n = [...f.lines].reverse().find(x => x.kind === l.kind && (!f.repeated || x.amount_kobo === body.amount_kobo && (!l.reference || x.reference === l.reference)));
        this.$nextTick(() => { const el = document.getElementById('paid-now'); if (el) el.scrollIntoView({ block: 'center' }); });
        this.paidNow = n ? { id: n.id, at: n.created_at, kind: n.kind, method: n.method, amount_kobo: n.amount_kobo, reference: n.reference, staff_name: n.staff_name, ref: f.booking.ref, guest: f.booking.guest.name, room: f.booking.room_number } : null;
      }
      this.folio = f; this.line = { kind: 'payment', method: 'cash', amount: '', description: '', reference: '' };
      return !f.repeated || f.balance_kobo <= 0;
    },
    lineTry: null,
    async voidLine(l) {
      const reason = await this.confirmAsk('Remove ' + l.description + ' (' + naira(l.amount_kobo) + ') from the bill?', { input: 'Why? (kept with the bill)', required: true, yes: 'Remove it', danger: true });
      if (!reason) return;
      const f = await this.run(() => this.api('POST', `/bookings/${this.param}/folio/${l.id}/void`, { reason }), 'Removed from the bill');
      if (f) this.folio = f;
    },
    // What cancelling (or a no-show) means for the money, under the hotel's
    // cancellation rule (T64): said in the question, before anything happens.
    async cancelMoney(ref) {
      const q = await this.api('GET', `/bookings/${ref}/cancel-quote`).catch(() => null);
      if (!q) return '';
      if (q.paid_kobo <= 0) return 'Nothing has been paid.';
      if (q.free) return 'Cancelling now is free: the ' + naira(q.paid_kobo) + ' paid is due back to the guest.';
      if (q.refund_kobo <= 0) return 'Too late for a free cancellation (it was free until ' + fmtTime(q.free_until) + '): the hotel keeps the ' + naira(q.kept_kobo) + ' paid.';
      return 'Too late for a free cancellation (it was free until ' + fmtTime(q.free_until) + '): the hotel keeps ' + naira(q.kept_kobo) +
        ' of the ' + naira(q.paid_kobo) + ' paid, and ' + naira(q.refund_kobo) + ' is due back to the guest.';
    },
    async cancelBooking(ref) {
      const money = await this.cancelMoney(ref);
      const reason = await this.confirmAsk('Cancel booking ' + ref + '?', { body: ['The room becomes free for these dates.', money].filter(Boolean).join(' '), input: 'Why is it cancelled?', yes: 'Cancel the booking', no: 'Keep it', danger: true });
      if (reason === false) return;
      return this.act(ref, 'cancel', { reason });
    },
    async noShow(ref) {
      const money = await this.cancelMoney(ref);
      if (!await this.confirmAsk('Mark ' + ref + ' as a no-show?', { body: ['The guest did not come; the room becomes free.', money].filter(Boolean).join(' '), yes: 'Mark as no-show', no: 'Keep it', danger: true })) return;
      return this.act(ref, 'no-show');
    },

    // ---- changing a stay ----
    async openChange() {
      const b = this.folio.booking;
      this.chg = { ref: b.ref, status: b.status, check_in: b.check_in, check_out: b.check_out, room_id: String(b.room_id),
        pricing: 'keep', rate: '', reason: '', from: b.status === 'checked_in' ? this.today : b.check_in, rooms: [], preview: null, err: '' };
      await this.chgRooms();
    },
    async chgRooms() {
      const c = this.chg;
      if (!c) return;
      // A guest already in only needs the room from today on.
      const from = c.from > c.check_in && c.from < c.check_out ? c.from : c.status === 'checked_in' && c.check_in < this.today ? this.today : c.check_in;
      c.rooms = [];
      if (c.check_out > from) {
        const q = new URLSearchParams({ check_in: from, check_out: c.check_out, except: c.ref });
        c.rooms = (await this.api('GET', '/free-rooms?' + q).catch(() => [])) || [];
      }
      // Their own room stays on the list, also when it is sold for later nights.
      const b = this.folio.booking;
      if (c.rooms.length && !c.rooms.some(r => r.id === b.room_id)) c.rooms.unshift({ id: b.room_id, number: b.room_number, type_name: b.room_type });
      this.chgPreview();
    },
    // Only the rest of the stay moves (T176): the first nights stay in the
    // room they were in, on the same bill.
    chgPart() { const c = this.chg; return !!c && Number(c.room_id) !== this.folio.booking.room_id && c.from > c.check_in && c.from < c.check_out; },
    chgBody(preview) {
      const c = this.chg;
      return { from: this.chgPart() ? c.from : '', check_in: c.check_in, check_out: c.check_out, room_id: Number(c.room_id), pricing: c.pricing,
        rate_kobo: toKobo(c.rate), reason: c.reason, preview };
    },
    async chgPreview() {
      const c = this.chg;
      if (!c) return;
      c.err = ''; c.preview = null;
      const b = this.folio.booking;
      if (c.pricing === 'keep' && c.check_in === b.check_in && c.check_out === b.check_out && Number(c.room_id) === b.room_id) return;
      if (c.pricing === 'rate' && toKobo(c.rate) <= 0) { c.err = 'Type the rate per night.'; return; }
      if (c.check_out <= c.check_in) { c.err = 'The departure must be after the arrival.'; return; }
      try { c.preview = await this.api('POST', `/bookings/${c.ref}/change`, this.chgBody(true)); }
      catch (e) { c.err = e.message; }
    },
    // ---- a stay in two rooms (T176) ----
    stayRooms() { return (this.folio && this.folio.rooms) || []; },
    stayRoomsText() { return this.roomsText(this.stayRooms()); },
    roomsText(l) { return (l || []).map((r, i) => (i ? 'then room ' : 'Room ') + r.room + ' ' + fmtDate(r.from) + ' to ' + fmtDate(r.to)).join(', '); },
    // The rooms of a stay, each once: "Rooms 101 and 205".
    roomNames(l, b) {
      const n = [...new Set((l || []).map(r => r.room))];
      return n.length > 1 ? 'Rooms ' + n.slice(0, -1).join(', ') + ' and ' + n.at(-1) : 'Room ' + (n[0] || b.room_number);
    },
    // The move still to come: the first room after the one the guest is in.
    nextRoom() {
      const l = this.stayRooms(), b = this.folio && this.folio.booking; if (!l.length || !['confirmed', 'checked_in'].includes(b.status)) return null;
      const at = l.map(r => r.room_id).lastIndexOf(b.room_id);
      return l.slice(at + 1).find(r => r.to > this.today) || null;
    },
    moveDue() { const n = this.nextRoom(); return !!n && this.folio.booking.status === 'checked_in' && n.from <= this.today; },
    async moveNow() {
      const n = this.nextRoom(), b = this.folio.booking; if (!n) return;
      if (!await this.confirmAsk('Move ' + b.guest.name + ' to room ' + n.room + ' now?', { body: 'Room ' + b.room_number + ' goes to cleaning. The bill stays the same.', yes: 'Move to room ' + n.room })) return;
      const r = await this.sendRoom('/bookings/' + b.ref + '/change', { room_id: n.room_id, from: this.today, pricing: 'keep', reason: 'Planned move' }, { room: 'Choose another room' });
      if (r === 'room') return this.openChange();
      if (r) { this.toast('Now in room ' + n.room); this.load(); }
    },
    async dropMove() {
      const n = this.nextRoom(), b = this.folio.booking; if (!n) return;
      if (!await this.confirmAsk('Stay in room ' + b.room_number + '?', { body: 'The move to room ' + n.room + ' is dropped, if room ' + b.room_number + ' is still free for those nights. The price stays as it is now.', yes: 'Drop the move' })) return;
      const from = b.status === 'checked_in' && n.from < this.today ? this.today : n.from;
      if (await this.run(() => this.api('POST', '/bookings/' + b.ref + '/change', { room_id: b.room_id, from, pricing: 'keep', reason: 'Move dropped' }), 'The guest stays in room ' + b.room_number)) this.load();
    },
    diffText(p) {
      const d = p.new_total_kobo - p.old_total_kobo;
      return d > 0 ? 'Guest pays ' + naira(d) + ' more (plus taxes)' : d < 0 ? naira(-d) + ' less for the guest' : 'Same price';
    },
    async saveChange() {
      const c = this.chg;
      const r = await this.sendRoom(`/bookings/${c.ref}/change`, this.chgBody(false), {});
      if (r && r !== 'room') { this.toast('Stay changed'); this.chg = null; this.load(); }
    },
    changeText(c) {
      const parts = [];
      if (c.old_check_in !== c.new_check_in || c.old_check_out !== c.new_check_out)
        parts.push(fmtDate(c.old_check_in) + ' – ' + fmtDate(c.old_check_out) + ' → ' + fmtDate(c.new_check_in) + ' – ' + fmtDate(c.new_check_out));
      if (c.old_room_id !== c.new_room_id) parts.push('room ' + c.old_room + ' → ' + c.new_room + (c.from ? ' from ' + fmtDate(c.from) : ''));
      if (c.old_total_kobo !== c.new_total_kobo) parts.push('room charge ' + naira(c.old_total_kobo) + ' → ' + naira(c.new_total_kobo));
      return parts.join(' · ') || 'price checked';
    },

    // ---- check-out rules and late check-out ----
    async loadCheckoutRules() { if (!this.has('settings.view')) return null; this.cor = await this.api('GET', '/settings/checkout').catch(() => null); return this.cor; },
    lateFeeText() {
      const r = this.cor;
      if (!r) return '';
      return r.late_fee_kobo > 0 ? naira(r.late_fee_kobo) : r.late_fee_pct > 0 ? r.late_fee_pct + '% of a night' : '';
    },
    async lateCheckout() {
      if (!await this.confirmAsk('Add the late check-out fee of ' + this.lateFeeText() + ' to the bill?', { yes: 'Add the fee' })) return;
      if (await this.run(() => this.api('POST', `/bookings/${this.param}/late-checkout`), 'Late check-out added to the bill')) this.load();
    },
    async loadCancelRules() {
      const r = await this.api('GET', '/settings/cancellation').catch(() => null);
      this.cxl = r ? { free_hours: String(r.free_hours), keep: r.keep } : null;
    },
    async saveCancelRules() {
      const r = await this.run(() => this.api('POST', '/settings/cancellation', { free_hours: Number(this.cxl.free_hours), keep: this.cxl.keep }), 'Cancellation rule saved');
      if (r) this.cxl = { free_hours: String(r.free_hours), keep: r.keep };
    },
    async loadCorForm() {
      const r = (await this.loadCheckoutRules()) || { check_in_time: '14:00', checkout_time: '12:00', late_fee_kobo: 0, late_fee_pct: 0 };
      this.corForm = { check_in_time: r.check_in_time, checkout_time: r.checkout_time, mode: r.late_fee_kobo > 0 ? 'fixed' : r.late_fee_pct > 0 ? 'pct' : 'none',
        amount: r.late_fee_kobo ? String(r.late_fee_kobo / 100) : '', pct: r.late_fee_pct || '' };
    },
    async saveCheckoutRules() {
      const f = this.corForm;
      const body = { check_in_time: f.check_in_time, checkout_time: f.checkout_time, late_fee_kobo: f.mode === 'fixed' ? toKobo(f.amount) : 0,
        late_fee_pct: f.mode === 'pct' ? Number(f.pct) || 0 : 0 };
      const r = await this.run(() => this.api('POST', '/settings/checkout', body), 'Check-in and check-out times saved');
      if (r) this.cor = r;
    },
    // ---- hotel profile (T25) ----
    async loadProfile() {
      const p = await this.api('GET', '/profile').catch(() => null);
      if (!p) return;
      this.profile = p;
      this.pf = { address: p.address, phone: p.phone, email: p.email, website: p.website };
    },
    async saveContact() {
      const p = await this.run(() => this.api('POST', '/profile', this.pf), 'Hotel profile saved');
      if (p) { this.profile = p; this.pf = { address: p.address, phone: p.phone, email: p.email, website: p.website }; }
    },
    // The picture itself is sent (not JSON); the server shrinks it to a logo.
    async uploadLogo(ev) {
      const file = ev.target.files[0];
      ev.target.value = '';
      if (!file) return;
      if (file.size > 3 * 1024 * 1024) { this.toast('Choose a picture under 3 MB', true); return; }
      this.busy = true;
      try {
        const res = await fetch(BASE + '/profile/logo', { method: 'POST', body: file,
          headers: { 'Content-Type': file.type || 'application/octet-stream', Authorization: 'Bearer ' + this.token } });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(data.error || 'The logo could not be saved');
        this.profile = data; this.toast('Logo saved');
      } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async removeLogo() {
      if (!await this.confirmAsk('Remove the logo?', { body: 'Bills and receipts will print without it.', yes: 'Remove', danger: true })) return;
      const p = await this.run(() => this.api('DELETE', '/profile/logo'), 'Logo removed');
      if (p) this.profile = p;
    },

    overstaying(b) { return !!(this.dash && this.dash.overstays && this.dash.overstays.includes(b.ref)); },

    // ---- invoices and receipts ----
    async loadInvSettings() { if (!this.invs) this.invs = await this.api('GET', '/settings/invoice').catch(() => null); return this.invs; },
    async makeInvoice() {
      const inv = await this.run(() => this.api('POST', `/bookings/${this.param}/invoices`, { bill_to: this.billTo }), 'Invoice made');
      if (!inv) return;
      this.billTo = ''; this.showBillTo = false;
      this.bookingInvoices = [inv, ...this.bookingInvoices];
      this.printInvoice(inv);
    },
    async printInvoice(inv) {
      if (!inv.snapshot) inv = await this.run(() => this.api('GET', '/invoices/' + inv.number));
      if (inv) this.printDoc({ kind: 'invoice', inv }, 'size: A4 portrait; margin: 14mm');
    },
    async invoiceStatus(inv, status) {
      let reason = '';
      if (status === 'void') { reason = await this.confirmAsk('Cancel invoice ' + inv.number + ' (' + naira(inv.total_kobo) + ')?', { input: 'Why?', required: true, yes: 'Cancel the invoice', no: 'Keep it', danger: true }); if (!reason) return; }
      const r = await this.run(() => this.api('POST', `/invoices/${inv.number}/status`, { status, reason }), 'Invoice ' + inv.number + ' is ' + ({ paid: 'paid', unpaid: 'not paid', void: 'cancelled' })[status]);
      if (r) this.load();
    },
    async loadInvoices() {
      if (!this.invf.from) { this.invf.from = this.today.slice(0, 8) + '01'; this.invf.to = this.today; }
      const r = await this.farList('invoices', '/invoices?' + new URLSearchParams(this.invf), v => { this.invoices = v; });
      if (r) this.invSum = { made: r.made, unpaid: r.unpaid_kobo, paid: r.paid_kobo };
    },
    invSum: { made: 0, unpaid: 0, paid: 0 },
    invItems(f) { return f.lines.filter(l => l.kind === 'charge' || l.kind === 'discount'); },
    invPayments(f) { return f.lines.filter(l => l.kind === 'payment' || l.kind === 'refund'); },
    async loadInvForm() {
      const s = (await this.loadInvSettings()) || { header: '', footer: '', receipt_width: 80 };
      this.invsForm = { header: s.header, footer: s.footer, receipt_width: String(s.receipt_width) };
    },
    async saveInvSettings() {
      const f = this.invsForm;
      const r = await this.run(() => this.api('POST', '/settings/invoice', { header: f.header, footer: f.footer, receipt_width: Number(f.receipt_width) }), 'Invoice and receipt details saved');
      if (r) this.invs = r;
    },
    async printReceipt(o) {
      const s = (await this.loadInvSettings()) || { header: '', footer: '', receipt_width: 80 };
      this.previewReceipt({ kind: 'receipt', o, s, w: s.receipt_width });
    },
    // Preview the same receipt that will be printed. The choice is per
    // print job, so changing paper never changes hotel-wide settings.
    previewReceipt(doc) {
      this.printing = { ...doc, w: String(doc.w) === '58' ? '58' : '80', preview: true, printed: new Date().toISOString() };
      this.$nextTick(() => document.getElementById('receipt-paper')?.focus());
    },
    async downloadReceiptPDF() {
      const doc = this.printing;
      if (!doc?.preview || this.busy) return;
      const path = doc.kind === 'payment'
        ? '/bookings/' + encodeURIComponent(doc.p.ref) + '/receipts/' + encodeURIComponent(doc.p.id) + '/pdf'
        : '/orders/' + encodeURIComponent(doc.o.ref) + '/receipt.pdf';
      this.busy = true;
      try {
        const res = await fetch(BASE + path + '?' + new URLSearchParams({ paper: doc.w }), {
          method: 'POST', headers: { Authorization: 'Bearer ' + this.token }
        });
        if (!res.ok) {
          const data = await res.json().catch(() => ({}));
          throw new Error(data.error || 'Receipt could not be issued. Refresh the record and try again.');
        }
        const blob = await res.blob();
        const link = document.createElement('a');
        link.href = URL.createObjectURL(blob);
        link.download = 'receipt-' + (doc.kind === 'payment' ? doc.p.ref + '-' + doc.p.id : doc.o.ref) + '.pdf';
        document.body.appendChild(link); link.click(); link.remove();
        setTimeout(() => URL.revokeObjectURL(link.href), 4000);
        const verify = res.headers.get('X-Receipt-Verification');
        if (this.printing === doc && verify) this.printing.verifyURL = verify;
        this.toast('Receipt downloaded');
      } catch (e) { this.toast(e.message || 'Receipt download failed', true); }
      finally { this.busy = false; }
    },
    printReceiptPreview() {
      if (!this.printing?.preview) return;
      const doc = { ...this.printing, preview: false };
      this.printDoc(doc, doc.w === 'A4' ? 'size: A4 portrait; margin: 12mm' : 'margin: 0');
    },
    closeReceiptPreview() {
      if (this.printing?.preview) this.printing = null;
    },
    receiptTitle(o) { return o.status === 'open' ? 'Bill' : o.status === 'charged' ? 'Charged to room' : o.status === 'void' ? 'Cancelled' : 'Receipt'; },

    // ---- close the day ----
    async loadDayClose() {
      const v = await this.run(() => this.api('GET', '/day-close'));
      if (!v) return;
      this.dc = v; this.dcPick = {}; this.dcSet = { ...v.settings };
      this.farList('closes', '/day-close', l => { if (this.dc) this.dc.recent = l; }, 10);
    },
    received(t) { return Object.values(t.payments || {}).reduce((a, b) => a + b, 0); },
    dcPicked() { return Object.keys(this.dcPick).filter(r => this.dcPick[r]); },
    async closeDay() {
      const d = this.dc.date, picked = this.dcPicked();
      let msg = 'Close ' + fmtDate(d) + '?\n\nIts figures will be frozen, and nothing more can be added to that day.';
      if (picked.length) msg += '\n\n' + (picked.length === 1 ? '1 booking will become a no-show and its room will be freed.' : picked.length + ' bookings will become no-shows and their rooms will be freed.');
      if (!await this.confirmAsk('Close ' + fmtDate(d) + '?', { body: msg.split('\n\n').slice(1).join(' '), yes: 'Close the day', danger: true })) return;
      const c = await this.run(() => this.api('POST', '/day-close', { date: d, no_shows: picked }), fmtDate(d) + ' is closed');
      if (c) await this.loadDayClose();
    },
    async saveDayClose() {
      const s = await this.run(() => this.api('POST', '/settings/day-close', this.dcSet), 'Saved');
      if (s) { this.dc.settings = s; this.dcSet = { ...s }; }
    },
    // Today: remind the desk of days that are over and not closed. A hotel
    // that has never closed a day isn't nagged; with the automatic close on,
    // only a backlog (it missed a run) is worth a word.
    dcReminder() {
      const v = this.dcToday;
      if (!v || !v.ready || !v.last_closed) return '';
      if (v.settings.auto && v.behind < 2) return '';
      return v.behind > 1 ? v.behind + ' days are waiting to be closed, from ' + fmtDate(v.date) + '.'
        : fmtDate(v.date) + " hasn't been closed yet.";
    },
    printClose(c) { this.printDoc({ kind: 'close', c }, false); },

    // ---- guests ----
    async loadGuests() {
      await this.farList('guests', '/guests?q=' + encodeURIComponent(this.gq), v => { this.guestList = v; });
    },
    async loadGuest() {
      this.mergeQ = ''; this.mergeHits = [];
      const p = await this.run(() => this.api('GET', '/guests/' + this.param));
      if (!p) return;
      if (String(p.id) !== this.param) { history.replaceState(null, '', '#/guest/' + p.id); this.param = String(p.id); }
      this.guest = p;
      this.farList('gstays', '/guests/' + p.id, v => { if (this.guest && this.guest.id === p.id) this.guest.bookings = v; });
    },
    editGuest() {
      const g = this.guest;
      this.ge = { name: g.name, phone: g.phone, email: g.email, notes: g.notes, details: { ...g.details } };
    },
    async saveGuest() {
      const p = await this.run(() => this.api('POST', '/guests/' + this.guest.id, this.ge), 'Guest saved');
      if (p) { this.guest = p; this.ge = null; }
    },
    async findMerge() {
      if (this.mergeQ.trim().length < 2) { this.mergeHits = []; return; }
      const list = (await this.api('GET', '/guests?limit=8&q=' + encodeURIComponent(this.mergeQ)).catch(() => [])) || [];
      this.mergeHits = list.filter(g => g.id !== this.guest.id);
    },
    async mergeInto(other) {
      if (!await this.confirmAsk('Merge ' + other.name + ' into ' + this.guest.name + '?', { body: 'Every booking of ' + other.name + ' (' + other.stays + (other.stays === 1 ? ' stay' : ' stays') + ') moves onto ' + this.guest.name + '. This cannot be undone.', yes: 'Merge', danger: true })) return;
      const p = await this.run(() => this.api('POST', `/guests/${this.guest.id}/merge`, { from_id: other.id }), 'Guests merged');
      if (p) { this.guest = p; this.mergeQ = ''; this.mergeHits = []; }
    },
    // New booking: offer a returning guest as the desk types a name or phone.
    async findReturning() {
      const n = this.nb;
      if (!n || n.guest_id) return;
      const digits = (n.phone || '').replace(/\D/g, '');
      const q = digits.length >= 6 ? n.phone : (n.name || '').trim().length >= 3 ? n.name : '';
      this.nbMatches = q ? ((await this.api('GET', '/guests?limit=5&q=' + encodeURIComponent(q)).catch(() => [])) || []) : [];
    },
    async useGuest(g) {
      const p = await this.run(() => this.api('GET', '/guests/' + g.id));
      if (!p) return;
      const n = this.nb;
      n.guest_id = p.id; n.name = p.name; n.phone = p.phone; n.email = p.email;
      Object.assign(n.reg, { id_type: p.details.id_type, id_number: p.details.id_number, nationality: p.details.nationality,
        address: p.details.address, company: p.details.company });
      this.nbGuest = p; this.nbMatches = [];
    },
    forgetGuest() { this.nb.guest_id = 0; this.nbGuest = null; this.findReturning(); },

    // ---- booking calendar ----
    async loadCalendar() {
      if (!this.calFrom) this.calFrom = addDays(this.today, -1);
      const cal = await this.run(() => this.api('GET', `/calendar?from=${this.calFrom}&days=${this.calDays}`));
      if (!cal) return;
      const byRoom = {}, dates = [];
      for (const st of cal.stays) (byRoom[st.room_id] = byRoom[st.room_id] || []).push(st);
      for (let i = 0; i < cal.days; i++) dates.push(addDays(cal.from, i));
      // Rooms taken each night (departed guests no longer hold the room).
      const free = dates.map(d => cal.rooms.length - cal.stays.filter(st => st.status !== 'checked_out' && st.check_in <= d && d < st.check_out).length);
      // One background for every row: weekends and today shaded.
      const w = 100 / cal.days;
      const bg = dates.map((d, i) => {
        const c = d === cal.today ? 'var(--acc-bg)' : [0, 6].includes(new Date(d + 'T00:00:00Z').getUTCDay()) ? 'var(--card2)' : 'transparent';
        return `${c} ${(i * w).toFixed(3)}% ${((i + 1) * w).toFixed(3)}%`;
      }).join(',');
      this.calByRoom = byRoom; this.calDates = dates; this.calFree = free; this.calBg = `linear-gradient(to right,${bg})`;
      this.cal = cal;
    },
    calMove(n) { this.calFrom = addDays(this.calFrom, n); this.loadCalendar(); },
    calToday() { this.calFrom = addDays(this.today, -1); this.loadCalendar(); },
    calSize(days) { this.calDays = days; this.loadCalendar(); },
    calCol() { return this.calDays > 20 ? 48 : 76; },
    // Phones: the first 7 days as a list of who arrives and leaves.
    calWeek() {
      const c = this.cal, num = {}; if (!c) return [];
      for (const r of c.rooms) num[r.id] = r.number;
      const live = c.stays.filter(st => st.status !== 'blocked' && st.status !== 'cancelled' && st.status !== 'no_show').map(st => ({ ...st, room_number: num[st.room_id] }));
      return this.calDates.slice(0, 7).map((d, i) => ({ d, free: this.calFree[i], arrive: live.filter(st => st.check_in === d), leave: live.filter(st => st.check_out === d) }));
    },
    // Bars run from the middle of the arrival day to the middle of the
    // departure day, so changeover days show both guests.
    barStyle(st) {
      const c = this.calCol(), days = this.cal.days;
      const a = nights(this.cal.from, st.check_in), b = nights(this.cal.from, st.check_out);
      const left = a < 0 ? 0 : (a + 0.5) * c, right = b > days ? days * c : (b + 0.5) * c;
      return `left:${left + 1}px;width:${Math.max(right - left - 2, 8)}px`;
    },
    barTitle(st) { return st.guest + ' · ' + fmtDate(st.check_in) + ' → ' + fmtDate(st.check_out) + ' · ' + label(st.status) + (st.source === 'online' ? ' · online' : ''); },
    calClick(ev, room) {
      const i = Math.floor(ev.offsetX / this.calCol());
      const d = this.calDates[i];
      if (!d || d < this.today) return;
      this.go('new', room.id + '|' + d);
    },
    dayNum(d) { return Number(d.slice(8)); },
    dayName(d) { return new Date(d + 'T00:00:00Z').toLocaleDateString('en-GB', { weekday: 'short', timeZone: 'UTC' }); },
    monthName(d) { return new Date(d + 'T00:00:00Z').toLocaleDateString('en-GB', { month: 'long', year: 'numeric', timeZone: 'UTC' }); },

    // ---- new booking ----
    async prepNew() {
      this.quote = null;
      this.nb = { check_in: this.today, check_out: addDays(this.today, 1), room_id: '', rate: '', name: '', phone: '', email: '',
        check_in_now: true, deposit: '', deposit_method: 'cash', reg: this.blankReg(), showReg: false, guest_id: 0 };
      this.nbMatches = []; this.nbGuest = null;
      this.loadRegSetup();
      const [roomId, date] = (this.param || '').split('|');
      if (date && /^\d{4}-\d{2}-\d{2}$/.test(date)) {
        this.nb.check_in = date; this.nb.check_out = addDays(date, 1); this.nb.room_id = roomId;
      }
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
    roomNo(id) { const r = this.freeRooms.find(r => String(r.id) === String(id)); return r ? r.number : ''; },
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
        deposit_kobo: toKobo(n.deposit), deposit_method: toKobo(n.deposit) > 0 ? n.deposit_method : '',
        registration: this.regBody(n.reg), guest_id: n.guest_id || 0 };
      let b = await this.sendRoom('/bookings', body, { wait: 'Book it, the guest will wait', room: 'Choose another room above' });
      if (b === 'room') { this.nb.room_id = ''; this.pickRoom(); return; }
      if (b === 'wait') {
        b = await this.run(() => this.api('POST', '/bookings', { ...body, check_in_now: false, arrived: true }));
        if (b) this.toast(b.guest.name + ' is waiting. You will be told when room ' + b.room_number + ' is ready.');
      } else if (b) this.toast('Booking created');
      if (b) this.go('booking', b.ref);
    },

    // ---- guest registration ----
    async loadRegSetup(force) {
      if (!this.has('settings.view')) return;
      if (!this.rs || force) this.rs = await this.api('GET', '/settings/registration').catch(() => null);
      if (this.rs) this.regReq = [...this.rs.required];
      return this.rs;
    },
    blankReg() {
      return { id_type: '', id_number: '', nationality: '', address: '', company: '', purpose: '',
        arriving_from: '', going_to: '', vehicle_plate: '', adults: 1, children: 0 };
    },
    regBody(f) { return { ...f, adults: Number(f.adults) || 1, children: Number(f.children) || 0 }; },
    idTypeList: [['nin', 'NIN'], ['passport', 'International passport'], ['drivers_licence', "Driver's licence"],
      ['voters_card', "Voter's card"], ['other', 'Other']],
    regText: [
      { key: 'id_number', label: 'ID number', ph: 'NIN, passport no.…' },
      { key: 'nationality', label: 'Nationality', ph: 'e.g. Nigerian' },
      { key: 'company', label: 'Company', ph: 'If on business' },
      { key: 'address', label: 'Home address', ph: 'Street, town, state', wide: true },
      { key: 'purpose', label: 'Purpose of visit', ph: 'Business, holiday, wedding…' },
      { key: 'arriving_from', label: 'Arriving from', ph: 'Town or country' },
      { key: 'going_to', label: 'Going to', ph: 'Next destination' },
      { key: 'vehicle_plate', label: 'Vehicle plate', ph: 'e.g. KJA 123 XY' },
    ],
    party(e) { if (!e || !e.adults) return ''; return e.adults + (e.adults === 1 ? ' adult' : ' adults') + (e.children ? ', ' + e.children + (e.children === 1 ? ' child' : ' children') : ''); },
    rv() { return this.regView || {}; }, // safe while the booking page swaps bookings
    fromTo(e) { return e.arriving_from || e.going_to ? (e.arriving_from || '?') + ' → ' + (e.going_to || '?') : ''; },
    pr(k) { return (this.printing && this.printing.r && this.printing.r[k]) || ''; },
    isReq(k) { return !!(this.rs && this.rs.required.includes(k)); },
    star(k) { return this.isReq(k) ? ' *' : ''; },
    idTypeName(t) {
      const known = this.idTypeList.find(x => x[0] === t);
      return (this.rs && this.rs.id_types[t]) || (known && known[1]) || (t ? label(t) : '');
    },
    regMissing(f) {
      if (!this.rs || !f) return [];
      return this.rs.fields.filter(x => this.rs.required.includes(x.key) && !String(f[x.key] || '').trim()).map(x => x.label);
    },
    walkInNeedsReg() { return this.nb && this.nb.check_in === this.today && this.nb.check_in_now; },
    async openReg(ref, checkInAfter) {
      await this.loadRegSetup();
      const form = await this.run(() => this.api('GET', `/bookings/${ref}/registration`));
      if (form) this.reg = { ref, checkInAfter: !!checkInAfter, form };
    },
    async saveReg() {
      const g = this.reg;
      const ok = await this.run(() => this.api('POST', `/bookings/${g.ref}/registration`, this.regBody(g.form)), 'Registration saved');
      if (!ok) return;
      this.reg = null;
      if (g.checkInAfter) await this.checkIn(g.ref); else this.load();
    },
    async saveRegSettings() {
      const rs = await this.run(() => this.api('POST', '/settings/registration', { required: this.regReq }), 'Check-in rules saved');
      if (rs) { this.rs = rs; this.regReq = [...rs.required]; }
    },
    async loadRegister() {
      if (!this.rg.from) { this.rg.from = this.today; this.rg.to = this.today; }
      await this.loadRegSetup();
      this.registerList = (await this.run(() => this.api('GET', `/register?from=${this.rg.from}&to=${this.rg.to}`))) || [];
    },
    // T131: the register as a PDF, made by the hotel server.
    async downloadRegister(q) {
      this.busy = true;
      try {
        const res = await fetch(BASE + '/register.pdf?' + q, { headers: { Authorization: 'Bearer ' + this.token } }).catch(() => null);
        if (!res || !res.ok) {
          const d = res ? await res.json().catch(() => ({})) : {};
          this.toast(d.error || 'The download failed. Check the connection to the hotel server.', true);
          return;
        }
        const m = /filename="([^"]+)"/.exec(res.headers.get('Content-Disposition') || '');
        const a = document.createElement('a');
        a.href = URL.createObjectURL(await res.blob());
        a.download = m ? m[1] : 'Guest register.pdf';
        document.body.appendChild(a); a.click(); a.remove();
        setTimeout(() => URL.revokeObjectURL(a.href), 4000);
        this.toast('Register downloaded');
      } finally { this.busy = false; }
    },
    registerGuests() { return this.registerList.reduce((n, e) => n + e.adults + e.children, 0); },
    // page: true = A4 landscape, false = A4 portrait, or any @page CSS
    // (receipts leave the paper size to the thermal printer).
    printDoc(doc, page) {
      let st = document.getElementById('page-size');
      if (!st) { st = document.createElement('style'); st.id = 'page-size'; document.head.appendChild(st); }
      const css = typeof page === 'string' ? page : 'size: A4 ' + (page ? 'landscape' : 'portrait') + '; margin: 12mm';
      st.textContent = '@page { ' + css + ' }';
      this.printing = { ...doc, printed: new Date().toISOString() };
      document.body.classList.add('printing-doc');
      this.$nextTick(() => window.print());
    },
    printCard() { this.printDoc({ kind: 'grc', b: this.folio.booking, r: this.regView }, false); },
    printRegister() {
      this.api('GET', `/register?from=${this.rg.from}&to=${this.rg.to}&print=1`).catch(() => {});
      this.printDoc({ kind: 'register', from: this.rg.from, to: this.rg.to, list: this.registerList }, true);
    },

    // ---- reports ----
    // The period is a month, or two dates; "to" in the form is the last day.
    period() {
      const p = this.rp;
      if (p.custom && p.from && p.to && p.to >= p.from) return { from: p.from, to: addDays(p.to, 1) };
      const from = (p.month || this.today.slice(0, 7)) + '-01';
      const d = new Date(from + 'T00:00:00Z'); d.setUTCMonth(d.getUTCMonth() + 1);
      return { from, to: d.toISOString().slice(0, 10) };
    },
    periodText() {
      const { from, to } = this.period();
      return this.rp.custom ? fmtDate(from) + ' – ' + fmtDate(addDays(to, -1)) : this.monthName(from);
    },
    // Each tab's figures carry the key of the period they are for. A new
    // period keeps the old figures on screen, faded, until the new ones come:
    // no empty flash, and nothing on the page ever reads a missing report.
    rkey() { const { from, to } = this.period(); return this.rgen + '|' + from + '|' + to; },
    async loadReport() {
      if (!this.rp.month) this.rp.month = this.today.slice(0, 7);
      if (!this.rp.from) { this.rp.from = this.rp.month + '-01'; this.rp.to = this.today; }
      this.rgen++;
      await this.loadReportTab();
    },
    async showReport(tab) { this.rtab = tab; await this.loadReportTab(); },
    async loadReportTab() {
      const t = this.rtab, key = this.rkey();
      if (this.rdata[t] && this.rdata[t]._key === key) return;
      const { from, to } = this.period();
      const path = { rooms: '/reports/summary', money: '/reports/payments', sales: '/reports/sales',
        tax: '/reports/taxes', stock: '/reports/stock', sources: '/reports/sources', profit: '/reports/profit' }[t];
      const q = t === 'stock' ? '' : `?from=${from}&to=${to}`;
      const d = t === 'tax' // its bills come a page at a time; the totals are for the whole period
        ? await this.farList('rtax', path + q, rows => { if (this.rdata.tax) this.rdata.tax.bills = rows; }, 0, r => ({ items: r.bills, page: r.page, size: r.size, total: r.bill_count }))
        : await this.run(() => this.api('GET', path + q));
      if (d && key === this.rkey()) { d._key = key; this.rdata = { ...this.rdata, [t]: d }; }
    },
    // CSV files come from the server (UTF-8 with BOM, for Excel). The token
    // travels in a header, so fetch the file and hand it to the browser.
    async download(name) {
      const { from, to } = this.period();
      const res = await fetch(BASE + (name==='kitchen'?'/kitchen/report?csv=1&date='+this.kDate:`/reports/csv/${name}?from=${from}&to=${to}`),
        { headers: { Authorization: 'Bearer ' + this.token } }).catch(() => null);
      if (!res || !res.ok) {
        const d = res ? await res.json().catch(() => ({})) : {};
        this.toast(d.error || 'The download failed. Check the connection to the hotel server.', true);
        return;
      }
      const m = /filename="([^"]+)"/.exec(res.headers.get('Content-Disposition') || '');
      const a = document.createElement('a');
      a.href = URL.createObjectURL(await res.blob());
      a.download = m ? m[1] : name + '.csv';
      document.body.appendChild(a); a.click(); a.remove();
      setTimeout(() => URL.revokeObjectURL(a.href), 2000);
    },
    // Today: the last 30 nights (tonight included), for admins.
    async loadTrend() {
      const q = `?from=${addDays(this.today, -29)}&to=${addDays(this.today, 1)}`;
      const [t, s] = await Promise.all([this.api('GET', '/reports/summary' + q).catch(() => null),
        this.api('GET', '/reports/sources' + q).catch(() => null)]);
      this.trend = t; this.trendSrc = s;
    },
    // Nights since the first one with a room sold, in the last 30: the Home
    // charts need a week of history, or they look broken (T62).
    historyNights() {
      const d = (this.trend && this.trend.daily) || [], first = d.findIndex(x => x.sold > 0);
      return first < 0 ? 0 : d.length - first;
    },
    // New booking's quick dates: arrive on `from`, stay `n` nights (at least 1)
    nbDates(from, n) {
      this.nb.check_in = from; this.nb.check_out = addDays(from, Math.max(1, n || 1)); this.loadFree();
    },
    sum(obj) { return Object.values(obj || {}).reduce((a, b) => a + b, 0); },
    share(n, total) { return total ? Math.round(100 * n / total) : 0; },

    // ---- setup ----
    adding: '', // the form that is open to add something
    setupTabs() {
      return [['types', 'Room types'], ['rooms', 'Rooms'], ['rates', 'Seasons & taxes'], ['menu', 'Bar & restaurant menu'], ['staff', 'Staff'], this.has('staff.manage') && ['roles', 'Roles & permissions'], ['profile', 'Hotel profile'],
        ['settings', 'Online booking'], ['checkin', 'Check-in & out'], ['invoices', 'Invoices & receipts'], (this.bk.available || this.has('data.export')) && ['backup', 'Backups & data']].filter(Boolean);
    },
    // The form that just opened is brought to the person, ready to type in.
    toForm(id) { this.$nextTick(() => { const f = document.getElementById('f-' + id); if (!f) return; f.scrollIntoView({ block: 'center' }); const i = f.querySelector('input:not([type=checkbox]),select'); if (i) i.focus({ preventScroll: true }); }); },
    openSetup(t) { this.tab = t; this.adding = ''; if (t === 'roles') this.loadRoles(); if (t === 'profile') this.loadProfile(); if (t === 'backup' && this.has('backup.manage')) this.loadBackup(); },
    async loadSetup() {
      this.adding = '';
      if (['staff', 'roles', 'rooms'].includes(this.param)) this.tab = this.param; // #/setup/staff
      this.types = (await this.run(() => this.api('GET', '/room-types'))) || [];
      this.rooms = (await this.run(() => this.api('GET', '/rooms'))) || [];
      if (this.has('staff.manage')) { this.staff = (await this.run(() => this.api('GET', '/staff'))) || []; this.loadRoles(); }
      if (this.has('backup.manage')) this.loadBackup();
      this.loadRegSetup(true);
      this.loadCorForm(); this.loadCancelRules();
      this.loadInvForm();
      this.rt = { id: 0, name: '', rate: '', weekend: '', capacity: 2, description: '', sell_online: true, bed: '', features: [] };
      this.seasons = (await this.run(() => this.api('GET', '/seasons'))) || [];
      this.taxes = (await this.run(() => this.api('GET', '/taxes'))) || [];
      this.se = { id: 0, name: '', start_date: this.today, end_date: this.today, room_type_id: '', rate: '', adjust_pct: 0, active: true };
      this.tx = { id: 0, name: '', pct: '', applies_to: 'all', in_bar_prices: false, active: true, effective_from: this.today };
      this.rm = { id: 0, number: '', room_type_id: this.types[0]?.id || '', active: true };
      this.sf = { username: '', full_name: '', role: 'frontdesk', password: '' };
      this.outlets = (await this.run(() => this.api('GET', '/outlets'))) || [];
      this.allMenu = (await this.run(() => this.api('GET', '/menu?all=1'))) || [];
      if (!this.stock.length) this.stock = (await this.run(() => this.api('GET', '/stock'))) || [];
      this.ol = { id: 0, name: '', active: true };
      this.om = { recipe:[], id: 0, outlet_id: this.outlets[0]?.id || '', name: '', category: '', price: '', kitchen: false, stock_item_id: '', stock_qty: 1, shop: false, active: true };
      this.loadPosSetup();
    },
    async saveOutlet() {
      const ok = await this.run(() => this.api('POST', '/outlets', this.ol), 'Saved');
      if (ok) this.loadSetup();
    },
    editMenu(m) { this.toForm('menu'); this.om = { ...m,recipe:(m.recipe||[]).map(p=>({...p})), price: String(m.price_kobo / 100), stock_item_id: m.stock_item_id || '' }; },
    async saveMenu() {
      const m = this.om;
      const body = { id: m.id, outlet_id: Number(m.outlet_id), name: m.name, category: m.category, price_kobo: toKobo(m.price),
        recipe:(m.recipe||[]).map(p=>({item:Number(p.item),qty:Number(p.qty)})), kitchen: m.kitchen, stock_item_id: m.stock_item_id ? Number(m.stock_item_id) : null, stock_qty: Number(m.stock_qty) || 1,
        shop: !!m.shop && !!m.stock_item_id, active: m.active };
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
      await this.loadClosed();
      if (this.order) this.order = this.orders.find(o => o.ref === this.order.ref) || null;
      await this.loadPosExtras();
    },
    closedDay: '', closedSum: { n: 0, kobo: 0 },
    async loadClosed() {
      const day = this.closedDay || this.today;
      const r = await this.farList('posclosed', '/orders/closed?outlet_id=' + this.outlet.id + '&date=' + day, v => { this.closed = v; }, 10);
      if (r) this.closedSum = { n: r.sold, kobo: r.sold_kobo };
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
      if (o) {
        this.order = o;
        if(o.browser_ticket) this.printDoc({kind:'ticket',text:o.browser_ticket},'margin: 0');
      }
    },
    liveLines() { return this.order ? this.order.lines.filter(l => !l.voided) : []; },
    async voidItem(l) {
      if (!await this.confirmAsk('Remove ' + l.qty + '× ' + l.name + '?', { body: naira(l.price_kobo * l.qty) + ' comes off the order.', yes: 'Remove', danger: true })) return;
      const o = await this.run(() => this.api('POST', `/orders/${this.order.ref}/lines/${l.id}/void`, {}), 'Removed');
      if (o) this.order = o;
    },
    async payOrder(method) {
      const o = await this.run(() => this.api('POST', `/orders/${this.order.ref}/pay`, { method }), 'Paid ' + naira(this.order.total_kobo));
      if (o) { this.lastReceipt = o; this.order = null; this.loadPos(); }
    },
    async startCharge() {
      this.inHouse = (await this.run(() => this.api('GET', '/in-house'))) || [];
      this.chargeRef = '';
    },
    async chargeOrder(delivery=false) {
      if (!this.chargeRef) return;
      const o = await this.run(() => this.api('POST', `/orders/${this.order.ref}/charge`, { booking_ref: this.chargeRef, delivery }), 'Charged to room');
      if (o) { this.lastReceipt = o; this.order = null; this.inHouse = []; this.loadPos(); }
    },
    async voidOrder() {
      if (!await this.confirmAsk('Cancel the whole order' + (this.order.label ? ' for ' + this.order.label : '') + '?', { body: 'Every item comes off and stock is put back.', yes: 'Cancel the order', no: 'Keep it', danger: true })) return;
      const o = await this.run(() => this.api('POST', `/orders/${this.order.ref}/void`, {}), 'Order cancelled');
      if (o) { this.order = null; this.loadPos(); }
    },

    // ---- kitchen ----
    async loadKitchen(quiet) {
      if (this.view !== 'kitchen') { clearInterval(this.kitchenTimer); return; }
      const tab=this.kTab;
      try {
        if(tab==='report'){
          if(!quiet)this.kStats=await this.api('GET','/kitchen/report?date='+this.kDate);
          return;
        }
        const list=await this.api('GET', '/kitchen'+(tab==='live'?'':'/'+tab));
        if(tab===this.kTab){this.tickets=list||[];this.kLoaded=true;this.kErr='';this.kAt=new Date().toISOString();}
      } catch (e) {
        // The 5-second refresh failed: keep the board, say since when it is old.
        if(tab===this.kTab)this.kErr=e.message;
        if (!quiet) this.toast(e.message, true);
      }
    },
    // A dish's state in plain words, and its colour (T101).
    dishWord(s) { return { new: 'Waiting', preparing: 'Cooking', ready: 'Ready to serve', dispatched: 'On the way to the room', delivered: 'Delivered', served: 'Served' }[s] || ''; },
    dishCls(s) { return { new: 'k-new', preparing: 'k-cook', ready: 'k-ready', dispatched: 'k-way', delivered: 'k-done', served: 'k-done' }[s] || ''; },
    nextStep(s) { return { new: ['preparing', 'Start cooking'], preparing: ['ready', 'Mark ready'], ready: ['served', 'Mark served'] }[s] || []; },
    // Dishes still to cook on a ticket, and how long its oldest has waited.
    ticketTodo(o) { return o.lines.filter(l => !l.voided && ['new', 'preparing'].includes(l.kitchen_status)).length; },
    ticketLate(o) {
      if (this.kTab === 'served' || !this.ticketTodo(o)) return '';
      const m = this.minutesAgo(o.created_at);
      return m >= 20 ? 'late' : m >= 10 ? 'soon' : '';
    },
    ticketTitle(o) { return o.room_service ? 'Room ' + o.room_number : o.table_name ? (/^table\b/i.test(o.table_name) ? o.table_name : 'Table ' + o.table_name) : o.label || o.ref; },
    kEmpty() {
      return { live: 'No dishes to cook. New orders appear here by themselves.', service: 'Nothing to serve or take to rooms right now.', served: 'No dishes served in the last 12 hours.' }[this.kTab] || 'Nothing here.';
    },
    secs(s) { s = Math.round(s || 0); return s < 60 ? s + ' s' : Math.floor(s / 60) + ' min' + (s % 60 ? ' ' + (s % 60) + ' s' : ''); },
    // One press, one change: a second press on the same dish while the first
    // is on its way does nothing (a repeated Recall would be refused, and
    // the cook would see an error for a change already made).
    async advance(l,action) {
      const to = action||this.nextStep(l.kitchen_status)[0];
      if (!to || this.kPending[l.id]) return;
      this.kPending[l.id] = true;
      try {
        const ok = await this.run(() => this.api('POST', (['dispatched','delivered'].includes(to)?'/kitchen/run/':'/kitchen/lines/') + l.id, { status: to }));
        if (ok) await this.loadKitchen(true);
      } finally { delete this.kPending[l.id]; }
    },
    minutesAgo(s) { return Math.max(0, Math.round((Date.now() - new Date(s)) / 60000)); },

    // ---- stock ----
    stTab: 'items', stFind: '', stLow: false, siOn: false,
    stockRows() {
      const q = this.stFind.trim().toLowerCase();
      return this.stock.filter(s => (!this.stLow || s.low) && (!q || (s.name + ' ' + (s.category || '')).toLowerCase().includes(q)));
    },
    stAsked() { return this.depart.Requests.filter(r => ['requested', 'approved'].includes(r.Status)); },
    addStockItem() { this.si = { id: 0, name: '', unit: 'pcs', reorder_level: 0, cost: '', active: true }; this.siOn = true; this.$nextTick(() => document.getElementById('si-name').focus()); },
    depart:null, depName:'', depItem:0, depFrom:1, depTo:2, depQty:'', depNote:'', depKind:'request', depStart:'', depEnd:'',
    async departmentData(){
      this.depStart ||= this.today; this.depEnd ||= this.today;
      this.depart=await this.run(()=>this.api('GET','/departments?from='+this.depStart+'&to='+this.depEnd));
      if(!this.has('stock.manage')) this.stock=this.depart?.Items || [];
      else await this.farList('requests','/departments',v=>{ if(this.depart) this.depart.Requests=v; },10);
    },
    requestState(r) { return { requested: 'Waiting for approval', approved: 'Approved by ' + r.Handler + ', not issued yet', issued: 'Issued by ' + r.Handler, cancelled: 'Cancelled by ' + r.Handler }[r.Status] || label(r.Status); },
    // Outlets still selling from the main store (the setting a new one starts
    // with) while some department holds stock of its own (T106).
    depLoose() {
      const d = this.depart; if (!d || !d.Balances) return [];
      const own = Object.entries(d.Balances).some(([id, items]) => id !== '1' && Object.values(items || {}).some(q => q > 0));
      return own ? this.outlets.filter(o => o.active && d.Outlets[o.id] === 1) : [];
    },
    async depSave(kind,request=0,outlet=0,to=this.depTo){
      const body={kind,request,outlet,to:Number(to),name:this.depName,item:Number(this.depItem),from:Number(this.depFrom),qty:Number(this.depQty),note:this.depNote};
      if(await this.run(()=>this.api('POST','/departments',body),'Saved')){
        this.depQty=this.depNote=this.depName=''; await this.loadStock();
      }
    },
    async loadStock() {
      if(this.has('stock.request'))await this.departmentData();
      if(!this.has('stock.manage')) return;
      this.outlets=(await this.run(()=>this.api('GET','/outlets')))||[];
      this.stock = (await this.run(() => this.api('GET', '/stock'))) || [];
      this.si = { id: 0, name: '', unit: 'pcs', reorder_level: 0, cost: '', active: true }; this.siOn = false;
    },
    async openItem(it) {
      this.item = it; this.mv = { kind: 'receive', qty: '', note: '' };
      this.moves = [];
      await this.farList('moves', `/stock/${it.id}/moves`, v => { this.moves = v; });
    },
    async moveItem() {
      const it = await this.run(() => this.api('POST', `/stock/${this.item.id}/move`, { kind: this.mv.kind, qty: Number(this.mv.qty), note: this.mv.note }), 'Stock updated');
      if (it) { await this.loadStock(); this.openItem(it); }
    },
    async saveStockItem() {
      const s = this.si;
      const ok = await this.run(() => this.api('POST', '/stock', { id: s.id, name: s.name, category:s.category||"", unit: s.unit, reorder_level: Number(s.reorder_level) || 0,
        cost_kobo: toKobo(s.cost), active: s.active }), 'Item saved');
      if (ok) this.loadStock();
    },
    editStockItem(it) { this.item = null; this.stTab = 'items'; this.siOn = true; window.scrollTo(0, 0); this.si = { ...it, cost: String(it.cost_kobo / 100) }; },
    lowCount() { return this.stock.filter(s => s.low).length; },
    qty(n) { n = Number(n) || 0; return Number.isInteger(n) ? String(n) : n.toFixed(3).replace(/0+$/, ''); },
    editType(t) { this.toForm('types'); this.rt = { ...t, features: [...(t.features || [])], bed: t.bed || '', rate: String(t.rate_kobo / 100), weekend: t.weekend_rate_kobo ? String(t.weekend_rate_kobo / 100) : '' }; },
    // "Queen bed · Air conditioning · Wi-Fi" for a room type's list row
    roomDetails(t) {
      const bed = (BED_TYPES.find(b => b[0] === t.bed) || [])[1];
      return [bed, ...(t.features || []).map(f => (ROOM_FEATURES.find(x => x[0] === f) || [])[1])].filter(Boolean).join(' · ');
    },
    async saveType() {
      const r = this.rt;
      const ok = await this.run(() => this.api('POST', '/room-types', { id: r.id, name: r.name, description: r.description,
        capacity: Number(r.capacity), rate_kobo: toKobo(r.rate), weekend_rate_kobo: toKobo(r.weekend), sell_online: r.sell_online,
        bed: r.bed || '', features: r.features || [] }), 'Room type saved');
      if (ok) this.loadSetup();
    },
    editSeason(x) { this.toForm('season'); this.se = { ...x, room_type_id: x.room_type_id || '', rate: x.rate_kobo ? String(x.rate_kobo / 100) : '' }; },
    async saveSeason() {
      const x = this.se;
      const ok = await this.run(() => this.api('POST', '/seasons', { id: x.id, name: x.name, start_date: x.start_date, end_date: x.end_date,
        room_type_id: x.room_type_id ? Number(x.room_type_id) : null, rate_kobo: toKobo(x.rate), adjust_pct: Number(x.adjust_pct) || 0, active: x.active }), 'Season saved');
      if (ok) this.loadSetup();
    },
    editTax(x) { this.toForm('tax'); this.tx = { ...x, pct: String(x.rate_bp / 100) }; },
    async saveTax() {
      const x = this.tx;
      const r = await this.run(() => this.api('POST', '/taxes', { id: x.id, name: x.name, rate_bp: Math.round(parseFloat(x.pct) * 100) || 0,
        applies_to: x.applies_to, in_bar_prices: x.applies_to === 'all' && !!x.in_bar_prices, active: x.active, effective_from: x.effective_from }));
      if (!r) return;
      // Guests who already arrived keep their taxes, so a change may start tomorrow.
      if (!r.active && r.effective_to > this.today) this.toast('Tax stopped. Guests who arrived today keep it; stays from ' + fmtDate(r.effective_to) + ' won\'t have it.');
      else if (r.active && r.effective_from > (x.effective_from || this.today)) this.toast('Tax saved. ' + (x.id ? 'Guests have already arrived under the old setting' : 'Guests have already arrived') + ', so it applies to stays checking in from ' + fmtDate(r.effective_from) + '.');
      else this.toast('Tax saved');
      this.loadSetup();
    },
    typeName(id) { return (this.types.find(t => t.id == id) || {}).name || 'All room types'; },
    editRoom(r) { this.toForm('rooms'); this.rm = { id: r.id, number: r.number, room_type_id: r.room_type_id, active: r.active }; },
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
    lockedTime(s) { return s.locked_until ? new Date(s.locked_until).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' }) : ''; },
    async unlockStaff(s) {
      if (await this.run(() => this.api('POST', `/staff/${s.id}/unlock`), s.username + ' can log in again')) { this.editing = null; this.loadSetup(); }
    },
    async signOutStaff(s) {
      if (!await this.confirmAsk('Sign ' + (s.full_name || s.username) + ' out on every phone and computer?', { yes: 'Sign them out', danger: true })) return;
      if (await this.run(() => this.api('POST', `/staff/${s.id}/sign-out`), s.username + ' is signed out everywhere')) this.editing = null;
    },

    // ---- own password ----
    openPassword() { this.pw = { current: '', next: '', again: '', err: '' }; },
    async changePassword() {
      const p = this.pw;
      p.err = '';
      if (p.next !== p.again) { p.err = 'The two new passwords are not the same.'; return; }
      this.busy = true;
      try {
        const r = await this.api('POST', '/auth/password', { current: p.current, new: p.next });
        const forced = this.me.must_change_password;
        this.token = r.token; localStorage.setItem(KEY, r.token);
        this.me = r.staff; this.pw = null;
        this.toast('Password changed. Any other phones or computers are signed out.');
        if (forced) { location.hash = this.deskTarget || '#/' + this.home(); this.deskTarget = ''; this.route(); }
      } catch (e) { p.err = e.message; }
      finally { this.busy = false; }
    },
    async signOutEverywhere() {
      if (!await this.confirmAsk('Sign out on every phone and computer?', { body: 'This one too. You will need your password to log in again.', yes: 'Sign out everywhere', danger: true })) return;
      if (await this.run(() => this.api('POST', '/auth/sign-out-everywhere'))) { this.pw = null; this.logout(); }
    },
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
