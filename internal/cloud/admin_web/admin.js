// Light or dark: the device's own choice until the person makes one. Set
// before the page is drawn.
const dark = window.matchMedia('(prefers-color-scheme: dark)');
const themeKept = () => { try { return localStorage.getItem('hms_admin_theme') || ''; } catch (e) { return ''; } };
const paint = t => {
  const on = (t || (dark.matches ? 'dark' : 'light')) === 'dark'; document.documentElement.dataset.theme = on ? 'dark' : 'light';
  const m = document.querySelector('meta[name=theme-color]'); if (m) m.content = on ? '#0b1220' : '#0c1a36';
};
paint(themeKept()); dark.addEventListener('change', () => paint(themeKept()));

// The platform console (T88, T230). One page that asks the server for one thing at a
// time: numbers already counted, and lists a page at a time. Where you are
// (screen, filters, page) is in the address, so back, forward and a copied
// link all work. The server decides who may do what; the menu only follows it.
const naira = k => '₦' + ((k || 0) / 100).toLocaleString('en-NG', { maximumFractionDigits: 0 });
const ZONE = { timeZone: 'Africa/Lagos' };
const fmtTime = s => s ? new Date(s).toLocaleString('en-GB', { ...ZONE, day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '';
const fmtHour = s => s ? new Date(s).toLocaleTimeString('en-GB', { ...ZONE, hour: '2-digit', minute: '2-digit' }) : '';
const dayLabel = d => d ? new Date(d.slice(0, 10) + 'T12:00:00Z').toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: d.slice(0, 4) === String(new Date().getFullYear()) ? undefined : 'numeric', ...ZONE }) : '';
const label = s => { s = String(s || '').replace(/_/g, ' '); return s.charAt(0).toUpperCase() + s.slice(1); };
const number = v => Number(v || 0).toLocaleString('en-NG');
const part = (n, all) => all ? Math.round(n * 1000 / all) / 10 + '%' : '';
const bytes = n => n >= 1e9 ? (n / 1073741824).toFixed(1) + ' GB' : n >= 1e6 ? (n / 1048576).toFixed(1) + ' MB' : Math.round((n || 0) / 1024) + ' KB';
const plural = (n, one, many) => number(n) + ' ' + (n === 1 ? one : many || one + 's');
const query = o => new URLSearchParams(Object.entries(o).filter(([, v]) => v !== '' && v != null)).toString();
const toKobo = n => Math.round(Number(n || 0) * 100);
const STATES = ['Abia', 'Adamawa', 'Akwa Ibom', 'Anambra', 'Bauchi', 'Bayelsa', 'Benue', 'Borno', 'Cross River', 'Delta', 'Ebonyi', 'Edo', 'Ekiti', 'Enugu', 'FCT', 'Gombe', 'Imo', 'Jigawa', 'Kaduna', 'Kano', 'Katsina', 'Kebbi', 'Kogi', 'Kwara', 'Lagos', 'Nasarawa', 'Niger', 'Ogun', 'Ondo', 'Osun', 'Oyo', 'Plateau', 'Rivers', 'Sokoto', 'Taraba', 'Yobe', 'Zamfara'];

// The menu: areas of work, each with its screens. An area is its name, its
// picture and its screens. A screen is its address, name, what it is for,
// picture, and the area of the account that may open it ("" is anyone).
const MENU = [
  ['Overview', [
    ['home', 'Platform overview', 'What needs a person today, and how the platform is doing', 'home', 'hotels guide', 'Overview']], 'home'],
  ['Hotels', [
    ['hotels', 'Registered hotels', 'Hotels that signed up to run on ghms.ng', 'hotel', 'hotels', 'All hotels'],
    ['signups', 'Registrations', 'Sign-ups that were started and not finished', 'user', 'support'],
    ['setup', 'Setup progress', 'What each registered hotel still needs before guests can book', 'check', 'hotels'],
    ['tasks', 'Follow-ups', 'What we promised to do for a registered hotel', 'task', 'support'],
    ['messages', 'Messages sent', 'SMS, email and WhatsApp sent for hotels', 'chat', 'hotels'],
    ['notices', 'Notices to owners', 'News on the owners’ dashboard', 'mail', 'hotels']], 'hotel'],
  ['Directory', [
    ['directory', 'Hotel directory', 'Search and check the hotel records we imported', 'list', 'guide', 'All records'],
    ['review', 'Review queue', 'Check who hotels are, where they are and what we may show', 'check', 'guide'],
    ['publish', 'Publishing', 'Which records may be public, and why others may not', 'eye', 'guide'],
    ['quality', 'Data quality', 'How complete the records are, and tools to mend many at once', 'chart', 'guide'],
    ['photos', 'Photo centre', 'Publish the hotels’ photos, mend them, and take them back', 'photo', 'guide'],
    ['imports', 'Import centre', 'Start, watch and check imports', 'down', 'guide'],
    ['places', 'Places', 'States, towns and LGAs: what we list and who has joined', 'flag', 'hotels guide']], 'list'],
  ['Map', [
    ['pindesk', 'Pin desk', 'Put hotels on the map, one after the other', 'pin', 'guide'],
    ['truth', 'What we know', 'Every state in numbers, and what to put right next', 'chart', 'guide', 'Numbers and lists of work'],
    ['positions', 'Hotel positions', 'Which hotels can be found by distance, and proposals to check', 'map', 'guide'],
    ['checker', 'Hotel checker', 'Compare records with the web and our own map, and audit the map', 'search', 'guide', 'Checker and audit']], 'map'],
  ['Guests', [
    ['guesthelp', 'Guest help', 'Guests who asked ghms.ng to look because their hotel had not answered', 'help', 'support'],
    ['enquiries', 'Enquiries', 'Messages, demo requests and reports from the site', 'mail', 'support'],
    ['reviews', 'Guest reviews', 'Reviews guests left after a stay', 'star', 'support']], 'help'],
  ['Money', [
    ['money', 'Subscriptions', 'What hotels owe and pay ghms.ng', 'bill', 'money'],
    ['income', 'Income ahead', 'What subscriptions should bring in, and trials that end soon', 'chart', 'money'],
    ['payments', 'Guest payments', 'What guests paid hotels online. This money belongs to the hotels', 'card', 'money'],
    ['featured', 'Featured hotels', 'Hotels shown first in their state', 'up', 'marketing']], 'card'],
  ['Growth', [
    ['leads', 'Hotel follow-up', 'Listed hotels on their way to registering', 'phone', 'guide'],
    ['visits', 'Visitors', 'Who visits ghms.ng and what they look for', 'chart', 'guide'],
    ['site', 'Google and adverts', 'Search engines, shared links and tracking', 'globe', 'marketing'],
    ['jobs', 'Hotel jobs', 'Job adverts and people looking for work: take down what breaks the rules', 'users', 'support']], 'chart'],
  ['System', [
    ['health', 'System health', 'The server, its jobs and its backups', 'pulse', 'health'],
    ['delivery', 'Integrations', 'SMS, email, WhatsApp, Telegram and Paystack', 'plug', 'all'],
    ['admins', 'Admin accounts', 'Who may sign in here, and what they may do', 'users', 'all'],
    ['audit', 'Admin activity', 'Everything admins changed', 'clock', 'all'],
    ['team', 'Team', 'Who did what', 'user', 'all'],
    ['month', 'Month report', 'One month beside the one before it', 'chart', 'all'],
    ['held', 'What we hold', 'Every table and the space it uses', 'list', 'all']], 'pulse'],
  ['My desk', [
    ['search', 'Search everything', 'Hotels, records, phones, payments, notes and more', 'search', ''],
    ['notes', 'Notes and labels', 'What we know and want to remember', 'task', ''],
    ['account', 'My sign-in', 'Your authenticator app and where you are signed in', 'lock', '']], 'me'],
];
const SCREENS = Object.fromEntries(MENU.flatMap(g => g[1]).map(s => [s[0], s]));
const ROLES = { super: 'Super administrator', reviewer: 'Reviewer', support: 'Support', finance: 'Finance', marketing: 'Marketing' };
const ROLE_TEXT = { super: 'Everything, also money, owners and admin accounts', reviewer: 'Directory records, photos and reports', support: 'Helps registered hotels: follow-ups, enquiries, password links', finance: 'Subscriptions, bills and payments', marketing: 'Directory, hotel follow-up, featured hotels and adverts' };
const FILTERS = { all: 'All registered hotels', open: 'Booking on', paused: 'Booking off', active: 'Had a booking this month', offline: 'Hotel PC silent for a day', suspended: 'Suspended', held: 'Waiting for an ownership check', edge: 'Has a hotel PC', cloud: 'Online only', paid: 'Paying', trial: 'On free trial', ending: 'Trial ends within 30 days', free: 'Free, no end date', unpaid: 'Payment due', missing: 'Setup not finished', listed: 'On the public list', verified: 'Listing verified', featured: 'Featured', owner: 'Owner’s phone proved', addressed: 'With an address', pinned: 'With a map pin', pin: 'No map pin', pictured: 'With photos', photos: 'No photos', rooms: 'No rooms', ready: 'Paystack ready', recent: 'Joined in this period', quiet: 'Gone quiet: no booking this month', tasks: 'Open follow-ups', sent: 'Sent SMS', smsFailed: 'SMS failed', failed: 'Any message failed', wa: 'WhatsApp on', notify: 'Guest messages off', unread: 'Figures could not be read' };
const BILL = { free: ['Free', 'blue'], trial: ['Free trial', 'blue'], active: ['Paid', 'good'], past_due: ['Payment due', 'warn'], suspended: ['Unpaid, stopped', 'bad'] };
const PAYSTACK = { ready: 'Ready', no_subaccount: 'No bank account yet', off: 'Off' };

// backTo puts the keyboard back where it was, once a closed window is gone.
const backTo = el => setTimeout(() => { if (el && el.isConnected) el.focus({ preventScroll: true }); }, 30);

// Answers kept while this tab is open, so going back shows a screen at once
// while it is asked for again. Only in memory: never in a cache or on disk.
const kept = new Map();
// As text too, so a kept page is always shown fresh, never with what was typed in it.
const keep = (path, data) => { kept.delete(path); kept.set(path, { data, text: JSON.stringify(data), at: new Date().toISOString() }); if (kept.size > 40) kept.delete(kept.keys().next().value); };
const scrolls = {}; // address -> how far down it was

// feed is one answer from the server, asked for again when the address
// changes. path is made from the address; null means ask nothing.
function feed(path, opt = {}) {
  let ctl = null, beat = null, look = null, mine = '', soon = null;
  // A list in pages is one whose address changes with the page. It takes the
  // number of rows the person chose, unless it says rows: false (T155).
  const at = (s, n) => path(n ? { ...s.p, page: n } : s.p, s);
  const inPages = s => opt.rows !== false && s.tab && at(s) && at(s) !== at(s, 7777);
  const ask_ = (s, n) => { const a = at(s, n); if (!a || !s.perPage || !inPages(s)) return a; const [to, q] = a.split('?'), v = new URLSearchParams(q || ''); v.set('size', s.perPage); return to + '?' + v; };
  return {
    d: null, err: '', loading: false, at: '',
    // A screen's own, or none: without these a list inside a screen would call
    // the screen's, and an open record's form was emptied by it (T230).
    got: null, start: null,
    init() {
      const tab = this.tab;
      this.load();
      this.$watch('route', () => { if (this.tab === tab) this.load(); });
      if (opt.every) beat = setInterval(() => { if (!document.hidden && this.tab === tab && opt.when(this)) this.load(true); }, opt.every);
      look = () => this.load(true); window.addEventListener('look', look);
      if (this.start) this.start();
    },
    destroy() { this.leaveFeed(); },
    leaveFeed() { clearTimeout(soon); window.removeEventListener('look', look); clearInterval(beat); if (ctl) ctl.abort(); },
    // load asks; an older question still on its way is dropped, so an old
    // answer can never replace a newer one.
    async load(again) {
      const ask = ask_(this); if (!ask) return;
      if (ask === mine && this.d && !again) return;
      if (ctl) ctl.abort(); clearTimeout(soon);
      const my = ctl = new AbortController(), old = kept.get(ask), shown = old && ask !== mine;
      if (shown) { this.d = JSON.parse(old.text); this.at = old.at; if (this.got) this.got(this.d); } else if (ask !== mine && opt.clear) this.d = null;
      mine = ask; this.loading = true;
      try {
        const data = await this.api('GET', ask, undefined, { signal: my.signal });
        if (ctl !== my) return;
        keep(ask, data); this.at = new Date().toISOString(); this.err = ''; if (opt.main !== false) this.fresh = this.at;
        // The same as what is already shown: leave it, and whatever was typed in it since.
        if (!shown || kept.get(ask).text !== old.text) { this.d = data; if (this.got) this.got(data); }
        soon = setTimeout(() => this.ahead(data, my), 400);
        this.$nextTick(() => this.landed());
      } catch (e) { if (e.name !== 'AbortError' && ctl === my) this.err = e.message; } finally { if (ctl === my) this.loading = false; }
    },
    // ahead fetches the next page while this one is read, so Next opens at once.
    // Not for someone saving data, and only one page at a time.
    async ahead(d, my) {
      if (ctl !== my || document.hidden || (navigator.connection || {}).saveData || !d || !(d.total > (d.page || 1) * d.size) || !inPages(this)) return;
      const next = ask_(this, (d.page || 1) + 1); if (kept.has(next)) return;
      try { const data = await this.api('GET', next, undefined, { signal: my.signal }); if (ctl === my) keep(next, data); } catch (e) { /* Next asks again */ }
    },
    reload() { return this.load(true); },
    // what a pager needs
    nums() { const d = this.d || {}; return { page: d.page || 1, total: d.total || 0, size: d.size || 25, rows: opt.rows !== false, go: n => this.set({ page: n }) }; },
  };
}

function admin() {
  return {
    ...pagerPage(),
    // The token lives in sessionStorage: it is gone when the tab closes.
    token: sessionStorage.getItem('hms_admin') || '', me: null, checking: true, email: '', password: '', code: '', needCode: false, error: '', loading: false,
    unsaved: '', route: '', tab: '', p: {}, open: false, slim: false, grp: '', cmd: false, theme: themeKept(), typing: null, fresh: '', offline: !navigator.onLine,
    toasts: [], dialog: null, proof: null, badges: {}, busy: false, byHand: false, askedFrom: null,
    MENU, SCREENS, FILTERS, STATES, ROLES, ROLE_TEXT,
    naira, fmtTime, fmtHour, dayLabel, label, number, part, bytes, plural,

    async init() {
      try { this.slim = localStorage.getItem('hms_admin_slim') === '1'; } catch (e) { /* private window */ }
      history.scrollRestoration = 'manual';
      document.addEventListener('click', e => { const a = e.target.closest('a[href^="#/"]'); if (a && !e.defaultPrevented && !e.ctrlKey && !e.metaKey) this.byHand = true; }, true);
      window.addEventListener('scroll', () => { if (this.route) scrolls[this.route] = window.scrollY; }, { passive: true });
      window.addEventListener('beforeunload', e => {
        if (this.unsaved) { e.preventDefault(); e.returnValue = ''; }
      });
      window.addEventListener('hashchange', () => this.arrive());
      window.addEventListener('online', () => { this.offline = false; this.again(); }); window.addEventListener('offline', () => { this.offline = true; });
      if (this.token) await this.enter();
      this.checking = false;
    },
    // ---- talking to the server ----
    async api(method, path, body, opt = {}) {
      let res;
      // A screen that gets no answer says so after 45 seconds, and never waits for ever.
      const wait = method === 'GET' && AbortSignal.any ? AbortSignal.any([AbortSignal.timeout(45000), ...(opt.signal ? [opt.signal] : [])]) : opt.signal;
      try {
        res = await fetch('/admin/api' + path, { method, signal: wait, headers: { ...(body instanceof FormData ? {} : { 'Content-Type': 'application/json' }), Authorization: 'Bearer ' + this.token }, body: body === undefined || body instanceof FormData ? body : JSON.stringify(body) });
      } catch (e) { if (e.name === 'AbortError') throw e; throw new Error(navigator.onLine ? 'The server did not answer. Try again in a moment.' : 'You are offline. Nothing was changed.'); }
      const data = await res.json().catch(() => ({}));
      if (res.status === 401 && path !== '/login') { this.leave(); throw new Error('Please sign in again'); }
      if (data.need_code) this.needCode = true;
      if (res.status === 403 && data.confirm) { // a change that could do harm: prove it is you, then go on
        if (!await this.prove()) throw new Error('Nothing was changed');
        return this.api(method, path, body, opt);
      }
      if (!res.ok) { const e = new Error(data.error || 'Something went wrong (' + res.status + ')'); e.status = res.status; throw e; }
      return data;
    },
    // act does one change, says how it went, and asks for the screen again.
    async act(path, body, done, method = 'POST') {
      if (this.busy) return false;
      this.busy = true;
      try { const r = await this.api(method, path, body || {}); kept.clear(); this.toast(r && r.next || done || 'Saved'); return r || true; }
      catch (e) { this.toast(e.message, true); return false; } finally { this.busy = false; }
    },
    async save(path, name) {
      try {
        const res = await fetch('/admin/api' + path, { headers: { Authorization: 'Bearer ' + this.token } });
        if (!res.ok) throw new Error((await res.json().catch(() => ({}))).error || 'The file could not be made');
        const a = document.createElement('a'); a.href = URL.createObjectURL(await res.blob()); a.download = name; a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 5000);
      } catch (e) { this.toast(e.message, true); }
    },
    toast(msg, bad) {
      const t = { id: Math.random(), msg, bad }; this.toasts.push(t); setTimeout(() => { this.toasts = this.toasts.filter(x => x.id !== t.id); }, bad ? 9000 : 5000);
      this.$nextTick(() => { const el = document.querySelector('.toasts'); if (el && el.showPopover) { try { el.hidePopover(); el.showPopover(); } catch (e) { /* not shown yet */ } } }); // above an open window
    },
    // ---- signing in and out ----
    async login() {
      this.error = ''; this.loading = true;
      try {
        const r = await this.api('POST', '/login', { email: this.email, password: this.password, code: this.code });
        this.token = r.token; sessionStorage.setItem('hms_admin', r.token); this.password = this.code = ''; this.needCode = false; await this.enter();
      } catch (e) { this.error = e.message; } finally { this.loading = false; }
    },
    async enter() {
      try { const me = await this.api('GET', '/me'); this.me = me; this.loadViews(); await this.arrive(); if (this.tab !== 'home') this.count(); }
      catch (e) { this.error = e.message; }
    },
    leave() { this.unsaved = ''; sessionStorage.removeItem('hms_admin'); kept.clear(); this.token = ''; this.me = null; },
    async logout() { try { await this.api('POST', '/logout', {}); } catch (e) { /* the sign-in had ended */ } sessionStorage.removeItem('hms_admin'); window.location.replace('/admin/'); },
    can(areas) { return !!this.me && (!areas || areas.split(' ').some(a => this.me.can[a])); },
    menu() { return MENU.map(g => [g[0], g[1].filter(s => this.can(s[4])), g[2]]).filter(g => g[1].length); },
    // One area is open at a time, so the whole menu fits a laptop without
    // scrolling. An account with few screens sees them all.
    few() { return this.menu().reduce((n, g) => n + g[1].length, 0) < 13; },
    isOpen(g) { return this.grp === g[0] || this.few() && !this.slim; },
    flip(g) { if (this.slim) return this.go(g[1][0][0]); this.grp = this.grp === g[0] ? '' : g[0]; },
    waiting(g) { return g[1].reduce((n, s) => n + (s[0] === 'imports' ? 0 : this.badges[s[0]] || 0), 0); },
    area() { const g = MENU.find(x => x[1].some(s => s[0] === this.tab)); return g && g[1].length > 1 ? g[0] : ''; },
    // light, dark, or as the device is
    recolour() { this.theme = this.theme === '' ? 'light' : this.theme === 'light' ? 'dark' : ''; try { if (this.theme) localStorage.setItem('hms_admin_theme', this.theme); else localStorage.removeItem('hms_admin_theme'); } catch (e) { /* private window */ } paint(this.theme); this.toast('Colours: ' + this.themeName().toLowerCase()); },
    themeName() { return { '': 'As this device', light: 'Light', dark: 'Dark' }[this.theme]; },
    // ---- go to anything ----
    launch() { if (this.cmd || !this.me || document.querySelector('dialog[open]')) return; this.askedFrom = document.activeElement; this.open = false; this.cmd = true; },
    launched() { this.cmd = false; backTo(this.askedFrom); },
    hotkey(e) {
      if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === 'k') { e.preventDefault(); this.launch(); return; }
      if (e.key === '/' && !e.ctrlKey && !e.metaKey && !/^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName) && !e.target.isContentEditable) { e.preventDefault(); this.launch(); }
    },
    tabs() { return [['home', 'Home'], ['directory', 'Hotels'], ['hotels', 'Hotels'], ['imports', 'Imports'], ['review', 'Review'], ['health', 'Health'], ['money', 'Money'], ['tasks', 'Follow-ups']].filter(t => this.can(SCREENS[t[0]][4])).filter((t, i, l) => l.findIndex(x => x[1] === t[1]) === i).slice(0, 5); },
    screen() { return SCREENS[this.tab] || SCREENS.home; },
    // The few numbers in the menu, asked for once and after changes.
    async count(g, s) { // the overview hands over what it has just asked for
      if (!this.me || !this.can('hotels guide')) return;
      try {
        if (!g && !s) {
          [g, s] = await Promise.all([this.can('guide') ? this.api('GET', '/guide/overview') : 0, this.can('hotels') ? this.api('GET', '/summary?days=30') : 0]);
          if (g) keep('/guide/overview', g);
        }
        g = g || {}; s = s || {};
        this.badges = { tasks: this.can('support') ? s.tasks_late : 0, enquiries: this.can('support') ? s.enquiries : 0, reviews: this.can('support') ? s.reviews_reported || 0 : 0, guesthelp: this.can('support') ? s.guest_help || 0 : 0, review: (g.reports_waiting || 0) + (this.can('all') ? g.claims_waiting || 0 : 0), imports: g.import && g.import.status === 'running' ? 1 : 0 };
      } catch (e) { /* only badges */ }
    },
    // ---- where we are ----
    to(tab, p = {}) { const q = query(p); return '#/' + tab + (q ? '?' + q : ''); },
    go(tab, p) { this.byHand = true; window.location.hash = this.to(tab, p); },
    // set changes filters: the page goes back to 1, and typing doesn't fill the history.
    set(change, quiet) {
      const p = { ...this.p, ...change }; if (Object.keys(change).some(k => k !== 'page' && k !== 'id')) delete p.page; if (p.page === 1) delete p.page;
      const to = this.to(this.tab, p); if (to === window.location.hash) return;
      if (quiet) { history.replaceState(null, '', to); this.arrive(true); } else { this.byHand = true; this.stay = true; window.location.hash = to; }
    },
    // type waits until the person stops typing.
    type(k, v) { clearTimeout(this.typing); this.typing = setTimeout(() => this.set({ [k]: v.trim() }, true), 300); },
    stay: false,
    async arrive(quiet) {
      if (!this.me) return;
      let [tab, q] = window.location.hash.replace(/^#\/?/, '').split('?');
      const first = MENU.flatMap(g => g[1]).find(s => this.can(s[4]));
      if (!SCREENS[tab] || !this.can(SCREENS[tab][4])) { tab = first[0]; q = ''; }
      const route = '#/' + tab + (q ? '?' + q : ''), params = Object.fromEntries(new URLSearchParams(q || '')), here = tab + '|' + (params.rec ? 'one' : '') + (['review', 'photos', 'quality'].includes(tab) ? params.view || '' : ''), same = this.here === here, hand = this.byHand || quiet, stay = this.stay;
      if (this.unsaved && route !== this.route) {
        if (this.busy || this.dialog || this.proof || !window.confirm('Discard your unsaved ' + this.unsaved + '?')) {
          history.replaceState(null, '', this.route);
          this.byHand = this.stay = false;
          return;
        }
        this.unsaved = '';
      }
      this.byHand = this.stay = false; this.back = hand ? 0 : scrolls[route] || 0; clearTimeout(this.typing);
      if (params.page) params.page = Number(params.page);
      this.here = here;
      // Another screen: take the old one down first, so nothing of it is worked out with the new filters.
      if (!same) { this.tab = ''; this.fresh = ''; await this.$nextTick(); if (this.here !== here) return; }
      this.p = params;
      this.tab = tab; this.route = route; this.open = false; if (!same) { this.grp = (MENU.find(g => g[1].some(s => s[0] === tab)) || [''])[0]; visited(tab); }
      document.title = this.screen()[1] + ' · ghms.ng console';
      if (!quiet && !stay) this.$nextTick(() => { window.scrollTo(0, this.back); if (hand && !same) { const m = document.getElementById('main'); if (m) m.focus({ preventScroll: true }); } const on = document.querySelector('aside nav [aria-current]'); if (on) on.scrollIntoView({ block: 'nearest' }); });
    },
    // ---- how many rows a list shows, in this browser ----
    perPage: (() => { try { const n = Number(localStorage.getItem('hms_admin_rows')); return [10, 25, 50].includes(n) ? n : 0; } catch (e) { return 0; } })(),
    rowsSet(n) {
      this.perPage = n; try { localStorage.setItem('hms_admin_rows', n); } catch (e) { /* private window */ }
      if (this.p.page || this.p.cpage) this.set({ page: 1, cpage: '' }); else window.dispatchEvent(new CustomEvent('look'));
    },
    back: 0, here: '',
    landed() { if (this.back) { window.scrollTo(0, this.back); this.back = 0; } }, // the list has arrived: go to where it was
    again() { kept.clear(); window.dispatchEvent(new CustomEvent('look')); if (this.me && this.tab !== 'home') this.count(); },
    squeeze() { this.slim = !this.slim; try { localStorage.setItem('hms_admin_slim', this.slim ? '1' : '0'); } catch (e) { /* private window */ } },
    // ---- saved lists ----
    views: [], naming: null,
    async loadViews() { try { this.views = await this.api('GET', '/views'); } catch (e) { /* only shortcuts */ } },
    canKeep() { return this.tab !== 'pindesk' && Object.keys(this.p).some(k => !['page', 'id', 'rec', 'view'].includes(k)); },
    nameView() { this.askedFrom = document.activeElement; this.naming = { name: '' }; },
    async keepView() { const p = { ...this.p }; delete p.page; delete p.id; delete p.rec; if (await this.act('/views', { name: this.naming.name, route: this.to(this.tab, p) }, 'Kept in the menu')) { this.naming = null; backTo(this.askedFrom); this.loadViews(); } },
    async dropView(v) { if (await this.ask('Remove “' + v.name + '” from the menu?', 'Only the shortcut goes.', 'Remove') && await this.act('/views/' + v.id + '/remove', {}, 'Removed')) this.loadViews(); },
    // ---- windows ----
    ask(title, text, yes = 'Yes', danger = false) { return new Promise(done => { this.askedFrom = document.activeElement; this.dialog = { title, text, yes, danger, done }; }); },
    answer(v) { const d = this.dialog; this.dialog = null; backTo(this.askedFrom); if (d) d.done(v); },
    prove() { return new Promise(done => { this.proof = { value: '', error: '', done }; }); },
    async proving() {
      const x = this.proof;
      try { await this.api('POST', '/confirm', this.me.mfa ? { code: x.value } : { password: x.value }); this.proof = null; x.done(true); }
      catch (e) { if (this.proof) { this.proof.error = e.message; this.proof.value = ''; } }
    },
    unproved() { const x = this.proof; this.proof = null; if (x) x.done(false); },
    bill: s => BILL[s] || [label(s), ''], paystack: s => PAYSTACK[s] || s,
    life(h) { return h.lifecycle === 'archived' ? ['Archived', ''] : h.lifecycle === 'published' ? ['Public', 'good'] : h.doubt ? ['Possible double', 'warn'] : !h.address_ok ? ['Needs address', 'warn'] : h.lifecycle === 'reviewed' ? ['Checked', 'blue'] : ['Not checked', '']; },
    async copy(text) { try { await navigator.clipboard.writeText(text); this.toast('Copied'); } catch (e) { this.toast('Select the text and copy it', true); } },
  };
}

// The screens this browser opened last, for the launcher.
const lately = () => { try { return JSON.parse(localStorage.getItem('hms_admin_last') || '[]').filter(t => SCREENS[t]); } catch (e) { return []; } };
const visited = tab => { try { localStorage.setItem('hms_admin_last', JSON.stringify([tab, ...lately().filter(t => t !== tab)].slice(0, 6))); } catch (e) { /* private window */ } };

// launcher finds a screen as one types, then hotels, records, phones and
// payments with the same search as "Search everything". An older question is
// dropped, so its answer can't replace a newer one.
function launcher() {
  let wait = null, ctl = null;
  return {
    q: '', at: 0, groups: [], busy_: false, err: '', asked: '',
    destroy() { clearTimeout(wait); if (ctl) ctl.abort(); },
    screens() {
      const q = this.q.trim().toLowerCase(), all = this.menu().flatMap(g => g[1].map(s => ({ s, g: g[0] })));
      const row = x => ({ key: 's' + x.s[0], icon: x.s[3], title: x.s[1], small: x.g === x.s[1] ? x.s[2] : x.g, to: this.to(x.s[0]) });
      if (!q) return lately().filter(t => t !== this.tab && this.can(SCREENS[t][4])).slice(0, 5).map(t => row(all.find(x => x.s[0] === t)));
      const worth = x => { const n = x.s[1].toLowerCase(); return n.startsWith(q) ? 0 : n.includes(' ' + q) ? 1 : n.includes(q) ? 2 : (x.g + ' ' + x.s[2]).toLowerCase().includes(q) ? 3 : 9; };
      return all.filter(x => worth(x) < 9).sort((a, b) => worth(a) - worth(b)).slice(0, 6).map(row);
    },
    lists() {
      const q = this.q.trim(), out = [], s = this.screens();
      if (s.length) out.push([q ? 'Screens' : 'Opened last', s]);
      if (q.length > 1) {
        for (const g of this.groups) out.push([g.name, g.rows.slice(0, 5).map(r => ({ key: g.name + r.id, icon: g.name === 'Registered hotels' ? 'hotel' : 'list', title: r.title, small: r.small, to: r.to }))]);
        out.push(['Everything', [{ key: 'all', icon: 'search', title: 'Search everything for “' + q + '”', small: 'Phones, payments, notes and more', to: this.to('search', { q }) }]]);
      }
      return out;
    },
    flat() { return this.lists().flatMap(g => g[1]); },
    typed() {
      this.at = 0; this.err = ''; clearTimeout(wait); if (ctl) ctl.abort();
      const q = this.q.trim(); if (q.length < 2) { this.groups = []; this.busy_ = false; return; }
      this.busy_ = true;
      wait = setTimeout(async () => {
        const my = ctl = new AbortController();
        try { const d = await this.api('GET', '/search?' + query({ q }), undefined, { signal: my.signal }); if (ctl === my) { this.groups = d.groups; this.busy_ = false; } }
        catch (e) { if (e.name !== 'AbortError' && ctl === my) { this.groups = []; this.busy_ = false; this.err = e.message; } }
      }, 220);
    },
    move(n) { const l = this.flat().length; if (!l) return; this.at = (this.at + n + l) % l; this.$nextTick(() => { const el = document.getElementById('go-' + this.at); if (el) el.scrollIntoView({ block: 'nearest' }); }); },
    pick(x) { x = x || this.flat()[this.at]; if (!x) return; this.cmd = false; this.byHand = true; window.location.hash = x.to; },
    index(x) { return this.flat().findIndex(y => y.key === x.key); },
  };
}

// ---- overview ----
function overview() {
  let again = null;
  return {
    destroy() { window.removeEventListener('look', again); },
    s: null, g: null, v: null, h: null, err: '', channel: 'SMS',
    init() { this.look(); again = () => this.look(); window.addEventListener('look', again); this.$watch('route', () => { if (this.tab === 'home') this.look(); }); },
    days() { return Number(this.p.days) || 30; },
    async look() {
      const paths = { s: this.can('hotels') && '/summary?days=' + this.days(), g: this.can('guide') && '/guide/overview' }, more = { v: this.can('guide') && '/guide/visits?days=30', h: this.can('health') && '/health' };
      const one = async ([k, path]) => {
        if (!path) return;
        const old = kept.get(path); if (old) this[k] = old.data;
        try { const d = await this.api('GET', path); keep(path, d); this[k] = d; this.fresh = new Date().toISOString(); this.err = ''; } catch (e) { this.err = e.message; }
      };
      await Promise.all(Object.entries(paths).map(one)); this.count(this.g, this.s); this.$nextTick(() => this.landed());
      Object.entries(more).forEach(one); // the first screen doesn't wait for these
    },
    need() { const g = this.g; return (g.no_address || 0) + (g.in_doubt || 0); },
    cards() {
      const g = this.g, c = this.s && this.s.counts, out = [];
      if (g) out.push(['Imported records', g.imported, 'Not registered hotels', this.to('directory')], ['Public listings', g.published, part(g.published, g.imported) + ' of imported records', this.to('directory', { queue: 'published' })]);
      if (c) out.push(['Registered hotels', c.all, number(c.active) + ' had a booking this month', this.to('hotels')]);
      if (g) out.push(['Records needing action', this.need(), 'No street address, or a possible double', this.to('review')]);
      if (!g && c) out.push(['Booking on', c.open, number(c.paused) + ' off', this.to('hotels', { filter: 'open' })], ['On free trial', c.trial, number(c.ending) + ' end within 30 days', this.to('hotels', { filter: 'trial' })], ['Paying', c.paid, number(c.unpaid) + ' owe us', this.to('hotels', { filter: 'paid' })]);
      return out;
    },
    // Public, waiting and archived records, as parts of one bar.
    parts() {
      const g = this.g, other = Math.max(0, g.imported - g.published - g.no_address - g.in_doubt - g.archived);
      return [['Public', g.published, 'var(--blue)', 'published'], ['No street address', g.no_address, 'var(--p2)', 'no_address'], ['Possible double', g.in_doubt, 'var(--p3)', 'doubles'], ['Other, not public', other, 'var(--p4)', ''], ['Archived', g.archived, 'var(--p5)', 'archived']].filter(x => x[1]);
    },
    top() { return [...this.g.states].sort((a, b) => b.published - a.published).slice(0, 6); },
    work() {
      const g = this.g, s = this.s, out = [];
      if (g) out.push(['pin', 'No street address', 'Can’t go public yet', g.no_address, this.to('directory', { queue: 'no_address' })], ['list', 'Possible doubles', 'Two records that may be one hotel', g.duplicates_waiting, this.to('review', { view: 'doubles' })], ['photo', 'Photos without permission', 'Private until someone documents the permission', g.images_waiting, this.to('photos')], ['phone', 'Phone numbers to check', 'Never used until approved', g.contacts_waiting, this.to('directory', { queue: 'contacts' })]);
      if (g && this.can('all')) out.push(['check', 'Ownership claims', 'Decide with a document and a phone call', g.claims_waiting, this.to('review', { view: 'claims' })]);
      if (g && g.reports_waiting) out.push(['mail', 'Reports from guests', 'Something is wrong on a page', g.reports_waiting, this.to('review', { view: 'reports' })]);
      if (s && this.can('support')) out.push(['task', 'Follow-ups', s.tasks_late ? number(s.tasks_late) + ' late' : 'None late', s.tasks, this.to('tasks')]);
      if (s && s.money && s.money.refunds_needed + s.money.subscription_refunds) out.push(['bill', 'Refunds to look at', 'Guest payments and subscriptions', s.money.refunds_needed + s.money.subscription_refunds, this.to('payments', { status: 'refund_needed' })]);
      return out;
    },
    // What needs a person, the worst first: a server fault, money, people who
    // wait, then records. What is empty is only named.
    needs() {
      const s = this.s, w = this.work(), out = [];
      for (const c of this.h ? this.h.checks : []) if (c.state === 'bad' || c.state === 'warn') out.push({ icon: 'pulse', title: c.name, small: c.text, n: null, to: this.to('health'), how: c.state });
      if (s && this.can('support') && s.guest_help) out.push({ icon: 'help', title: 'Guests waiting for ghms.ng', small: 'Their hotel had not answered', n: s.guest_help, to: this.to('guesthelp'), how: 'bad' });
      for (const x of w) if (x[3]) out.push({ icon: x[0], title: x[1], small: x[2], n: x[3], to: x[4], how: x[1].startsWith('Refunds') || x[1] === 'Follow-ups' && s.tasks_late ? 'bad' : x[1] === 'Ownership claims' || x[1] === 'Reports from guests' || x[1] === 'Follow-ups' ? 'warn' : '' });
      if (s && this.can('support') && s.enquiries) out.push({ icon: 'mail', title: 'Enquiries', small: 'From the site, not answered', n: s.enquiries, to: this.to('enquiries'), how: 'warn' });
      if (s && this.can('support') && s.reviews_reported) out.push({ icon: 'star', title: 'Reviews reported', small: 'Decide whether they stay', n: s.reviews_reported, to: this.to('reviews', { rep: 1 }), how: 'warn' });
      const rank = { bad: 0, warn: 1, '': 2 };
      return out.map((x, i) => [x, i]).sort((a, b) => rank[a[0].how] - rank[b[0].how] || a[1] - b[1]).map(x => x[0]);
    },
    clear() { return this.work().filter(x => !x[3]).map(x => x[1].toLowerCase()); },
    all() {
      const g = this.g, s = this.s, c = s && s.counts, out = [], d = q => this.to('directory', { queue: q }), h = f => this.to('hotels', { filter: f });
      if (g) out.push(['Directory records', [['Imported', g.imported, this.to('directory')], ['Public', g.published, d('published')], ['Shown to Google', g.searchable, d('published')], ['New, not checked', g.drafts, d('draft')], ['With a street address', g.with_address, d('addressed')], ['With an approved phone', g.verified_contacts, d('phoned')], ['With an approved map pin', g.verified_pins, d('pinned')], ['With an approved photo', g.licensed_photos, d('pictured')], ['Approved photos', g.images_approved, this.to('photos', { status: 'approved' })], ['With an approved owner', g.approved_claims, d('claimed')]]]);
      if (c) out.push(['Registered hotels', [['Completed registrations', c.all, h('all')], ['Booking on', c.open, h('open')], ['Booking off', c.paused, h('paused')], ['Had a booking this month', c.active, h('active')], ['On the public list', c.listed, h('listed')], ['Setup not finished', c.missing, h('missing')], ['Owner’s phone proved', c.owner, h('owner')], ['With an address', c.addressed, h('addressed')], ['With a map pin', c.pinned, h('pinned')], ['With photos', c.pictured, h('pictured')], ['Ownership to check', c.held, h('held')], ['Hotel PC silent for a day', c.offline, h('offline')], ['Suspended by us', c.suspended, h('suspended')]].concat(this.can('support') ? [['Unfinished registrations', Object.values(s.stages).reduce((a, b) => a + b, 0), this.to('signups')]] : [])]);
      if (c) {
        const m = [['Paying', c.paid, h('paid')], ['On free trial', c.trial, h('trial')], ['Trial ends within 30 days', c.ending, h('ending')], ['Payment due', c.unpaid, h('unpaid')], ['Free, no end date', c.free, h('free')]];
        if (s.money) m.push(['Subscriptions this month', naira(s.money.subscriptions_month_kobo), this.to('money', { kind: 'paid' })], ['Guest payments this month', naira(s.money.payments_month_kobo), this.to('payments')]);
        out.push(['Subscriptions and money', m]);
        const sum = k => s.daily.reduce((n, x) => n + x[k], 0), t = [['SMS sent', sum('SMS'), this.to('messages', { days: this.p.days })], ['Emails sent', sum('Email'), this.to('messages', { days: this.p.days })], ['WhatsApp sent', sum('WA'), this.to('messages', { days: this.p.days })], ['Failed messages', sum('Failed'), this.to('messages', { filter: 'failed', days: this.p.days })]];
        if (this.can('support')) t.push(['Open follow-ups', s.tasks, this.to('tasks')], ['Enquiries waiting', s.enquiries, this.to('enquiries')]);
        if (this.v) t.push(['Visitors, 30 days', this.v.now.visitor, this.to('visits')], ['Searches, 30 days', this.v.now.Searched, this.to('visits')]);
        out.push(['Messages, support and visits', t]);
      }
      return out;
    },
    values() { return this.s.daily.map(d => d[this.channel]); },
    tall() { return Math.max(1, ...this.values()); },
    fine() { const l = this.h ? this.h.checks : []; return number(l.filter(c => c.state === 'ok').length) + ' of ' + number(l.length) + ' checks are fine'; },
    worst() { const l = this.h ? this.h.checks : []; return [...l].sort((a, b) => ['bad', 'warn', 'ok', 'off'].indexOf(a.state) - ['bad', 'warn', 'ok', 'off'].indexOf(b.state)); },
  };
}

// ---- registered hotels ----
// hotelPick finds a hotel by typing; the page never holds them all.
function hotelPick() {
  let wait = null, ctl = null;
  return {
    word: '', found: [],
    hunting(v) { clearTimeout(wait); wait = setTimeout(async () => {
      if (ctl) ctl.abort(); ctl = new AbortController(); if (v.trim().length < 2) { this.found = []; return; }
      try { this.found = (await this.api('GET', '/hotels?' + query({ q: v.trim(), size: 8, sort: 'name' }), undefined, { signal: ctl.signal })).hotels; } catch (e) { if (e.name !== 'AbortError') this.toast(e.message, true); }
    }, 300); },
    choose(h) { this.chosen = h; this.word = h.name; this.found = []; },
    chosen: null,
  };
}

function oneHotel() {
  return {
    h: null, bills: null, log: null, secret: null, view: 'about', err: '', own: { price: '', minimum: '', until: '' }, days: 7, why: '', note: '', stop: false, hide: '', opener: null,
    async init() { this.opener = document.activeElement; await this.look(); },
    shut() { this.set({ id: '' }, true); backTo(this.opener); },
    async look() {
      const id = this.p.id;
      try {
        const h = await this.api('GET', '/hotels/' + id); if (this.p.id !== id) return; this.h = h;
        if (this.can('money')) { const b = await this.api('GET', '/hotels/' + id + '/billing'); if (this.p.id === id) this.bills = b; }
      } catch (e) { this.err = e.message; }
    },
    seen(h) { return h.mode === 'cloud' ? ['Online only', 'blue'] : h.online ? ['PC online', 'good'] : !h.last_seen ? ['PC never connected', 'bad'] : ['PC silent since ' + fmtTime(h.last_seen), h.offline_long ? 'bad' : 'warn']; },
    async change(path, body, done) { const r = await this.act('/hotels/' + this.h.id + path, body, done); if (r) { this.why = this.note = ''; this.stop = false; await this.look(); this.again(); } return r; },
    async paidByHand(i, months) { const kobo = months === 12 ? i.year_kobo : i.amount_kobo; if (!await this.ask('Did ' + naira(kobo) + ' arrive?', 'Check your bank first. ' + this.h.name + ' is marked as paid for ' + (months === 12 ? 'a year' : 'one month') + '. This can’t be taken back here.', 'It arrived')) return; await this.change('/billing/paid', { invoice: i.id, months, reason: this.why }, 'Bill paid'); },
    async ownPrice(end) { const o = this.own; if (await this.change('/billing/price', { price_per_room_kobo: end ? null : toKobo(o.price), minimum_kobo: end || o.minimum === '' ? null : toKobo(o.minimum), until: end ? '' : o.until, reason: this.why }, 'Saved for its next bill')) this.own = { price: '', minimum: '', until: '' }; },
    async history() { this.view = 'history'; if (!this.log) try { this.log = await this.api('GET', '/hotels/' + this.h.id + '/audit'); } catch (e) { this.toast(e.message, true); } },
    async suspend(on) { if (!on && !await this.ask('Switch booking back on?', this.h.name + ' can take online bookings again.', 'Switch on')) return; await this.change('/suspend', { suspended: on, reason: on ? this.why : '' }, on ? 'Online booking stopped' : 'Online booking is back on'); },
    async password() {
      if (!await this.ask('Send a password link?', 'The owner of ' + this.h.name + ' gets a link to choose a new password, on the phone they proved is theirs. It works once, for an hour. Their old password works until they use it.', 'Send the link')) return;
      const r = await this.change('/reset-owner', {}, 'Done'); if (!r) return;
      this.secret = r.sent ? { title: 'Link sent by ' + r.sent, lines: [], note: 'It works once, for 60 minutes.' } : { title: 'Give the owner this link', lines: [r.link], note: 'No message could be sent. Call the owner’s own number first. The link works once, for 60 minutes, and is not shown again.' };
    },
    async pairing() {
      if (!await this.ask('Make a pairing code?', 'Use it to connect a hotel PC for ' + this.h.name + '. The PC in use keeps working until the code is used on another one.', 'Make the code')) return;
      const r = await this.change('/pairing-code', {}, 'Code made'); if (r) this.secret = { title: 'Pairing code', lines: [r.code], note: 'Works for ' + r.expires_in_hours + ' hours. Not shown again.' };
    },
    async listing(action) { if (action === 'hide' && this.note.trim().length < 3) return this.toast('Write why it is hidden', true); if (await this.act('/directory', { action, slug: this.h.slug, reason: this.note }, 'Saved')) { this.note = ''; await this.look(); this.again(); } },
  };
}

function followUps() { return { ...feed(p => '/list/' + (p.done ? 'tasks_closed' : 'tasks') + '?' + query({ q: p.q, page: p.page, hotel: p.hotel })), ...hotelPick(), what: '', due: '', urgent: false,
  start() { if (this.p.hotel) this.api('GET', '/hotels/' + this.p.hotel).then(h => this.choose(h)).catch(() => {}); },
  late(t) { return !t.closed && (t.due < new Date().toLocaleDateString('sv-SE', ZONE)); },
  async add() { if (!this.chosen) return this.toast('Choose a hotel from the list', true); if (await this.act('/tasks', { action: 'create', hotel: this.chosen.id, due: this.due, priority: this.urgent ? 'urgent' : 'normal', subject: this.what }, 'Follow-up added')) { this.what = ''; this.urgent = false; this.reload(); this.count(); } },
  async flip(t) { if (await this.act('/tasks', { action: t.closed ? 'reopen' : 'close', id: t.id, hotel: t.hotel }, t.closed ? 'Open again' : 'Done')) { this.reload(); this.count(); } } }; }

// ---- money ----
function money() { return { ...feed(p => p.kind === 'prices' ? null : '/ledger?' + query({ kind: p.kind || 'open', q: p.q, page: p.page, months: 1 })), set_: null, refer: null, tried: null, priceError: '', revision: 0,
  start() { this.prices(); this.$watch('route', () => {
    this.revision++; this.set_ = this.tried = this.refer = null; this.prices();
  }); },
  async prices() {
    if (this.p.kind !== 'prices' || this.set_) return;
    const revision = ++this.revision;
    this.priceError = '';
    try { const p = await this.api('GET', '/billing/settings');
      if (revision !== this.revision) return;
      this.set_ = { price: p.price_per_room_kobo / 100, minimum: p.minimum_kobo / 100, after: p.extra_after, extra: p.extra_room_kobo / 100, yearFree: p.year_months ? 12 - p.year_months : 0, first: p.founding_hotels, firstDays: p.founding_days, left: p.founding_hotels ? p.founding_left : null, highest: p.count_highest, trial: p.trial_days, grace: p.grace_days, updated: p.updated_at, run: p.last_run }; if (this.can('all')) {
        const info = await this.api('GET', '/directory');
        if (revision === this.revision) this.refer = info.days;
      }
    } catch (e) {
      if (revision !== this.revision) return;
      if (this.set_) this.toast(e.message, true);
      else this.priceError = e.message || 'Prices could not be loaded.';
    }
  },
  body() {
    const s = this.set_, free = Number(s.yearFree);
    return { price_per_room_kobo: toKobo(s.price), minimum_kobo: toKobo(s.minimum), extra_after: Number(s.after), extra_room_kobo: toKobo(s.extra), year_months: free ? 12 - free : 0,
      founding_hotels: Number(s.first), founding_days: Number(s.firstDays), count_highest: !!s.highest, trial_days: Number(s.trial), grace_days: Number(s.grace) };
  },
  // The owner's plan of December 2026: a starting point, saved only on Save.
  editedPrice() { this.unsaved = 'prices'; this.tried = null; },
  suggest() { this.editedPrice(); Object.assign(this.set_, { price: 1500, minimum: 7500, after: 50, extra: 1000, yearFree: 2, first: 100, firstDays: 365, left: null, highest: true, trial: 30, grace: 3 }); },
  async tryPrices(form) {
    if (this.busy || !form.reportValidity()) return;
    const body = this.body(), revision = this.revision;
    this.tried = null; this.busy = true;
    try {
      const result = await this.api('POST', '/billing/preview', body);
      if (revision === this.revision && this.set_ && JSON.stringify(body) === JSON.stringify(this.body())) this.tried = result;
    } catch (e) { this.toast(e.message, true); }
    finally { this.busy = false; }
  },
  ranWords(r) { return 'Bills last checked ' + fmtTime(r.at) + ': ' + plural(r.hotels, 'hotel') + ' in ' + (r.took_ms / 1000).toFixed(1) + ' seconds, ' + plural(r.bills, 'new bill') + ', ' + plural(r.messages, 'reminder') + ' sent' + (r.unsent ? ', ' + r.unsent + ' to try again' : '') + (r.errors ? ', ' + plural(r.errors, 'problem') : '') + '.'; },
  async savePrices() {
    if (this.busy) return;
    const body = this.body();
    if (!await this.ask('Change the prices?', 'Each hotel pays the new price from its next bill. Bills already sent keep their amount.', 'Change')) return;
    if (!this.set_ || JSON.stringify(body) !== JSON.stringify(this.body())) return;
    if (await this.act('/billing/settings', body, 'Prices saved')) { this.unsaved = ''; this.set_ = this.tried = null; this.prices(); }
  } }; }

function featured() { return { ...feed(p => '/list/feature?' + query({ q: p.q, page: p.page })), ...hotelPick(), o: null, from: '', until: '',
  async start() { try { const o = await this.api('GET', '/featured'); this.o = { week: o.Week / 100, month: o.Month / 100, slots: o.Slots }; } catch (e) { this.toast(e.message, true); } },
  settings() { return this.act('/featured', { action: 'settings', week: toKobo(this.o.week), month: toKobo(this.o.month), slots: Number(this.o.slots) }, 'Prices saved'); },
  async grant() { if (!this.chosen) return this.toast('Choose a hotel from the list', true); if (await this.act('/featured', { action: 'grant', slug: this.chosen.slug, start: this.from, end: this.until }, this.chosen.name + ' is featured')) this.reload(); },
  async stop(f) { if (await this.ask('Stop featuring ' + f.name + '?', 'It goes back to its normal place today.', 'Stop', true) && await this.act('/featured', { action: 'stop', id: f.id }, 'Stopped')) this.reload(); } }; }

// ---- integrations ----
const PROVIDERS = { sms: ['Termii SMS', 'sms'], email: ['Email (SMTP)', 'email'], whatsapp: ['WhatsApp', 'whatsapp'], telegram: ['Telegram bot and alerts', ''] };
function integrations() { return { ...feed(() => '/delivery'), PROVIDERS, use: null, edit: null, test: {}, opener: null, dns: null,
  async start() { try { this.use = (await this.api('GET', '/summary?days=30')).channels; } catch (e) { /* numbers only */ } },
  open_(ch) { const d = this.d; this.opener = document.activeElement; this.edit = { channel: ch, key: '', password: '', user: '', chat: d.chat, device: d.device, templates: (d.templates || '').split(',').join('\n'), sender: d.sender, route: d.route, host: d.host || '', port: d.port || '587', from: d.from, kind: ch === 'email' ? d.kind : '' }; if (ch === 'email') { this.edit.user = d.user || ''; this.way_(true); } },
  // T118: how email is sent, and what each way needs
  wayOf() { return ((this.d && this.d.ways) || []).find(w => w.id === (this.edit || {}).kind) || { ports: ['587'], login: 'User name', pass: 'Password', note: '' }; },
  way_(keep) { const w = this.wayOf(), e = this.edit; if (w.host) e.host = w.host; else if ((w.hosts || []).length && !w.hosts.includes(e.host)) e.host = w.hosts[0]; else if (!keep && !(w.hosts || []).length && ['smtp.gmail.com', 'smtp.office365.com', 'smtp.zoho.com'].includes(e.host)) e.host = '';
    if (!w.ports.includes(e.port)) e.port = w.ports[0]; },
  keepsPass() { const d = this.d, e = this.edit; return !!(d.email_custom && e.host === d.host && (e.user || '').toLowerCase() === (d.user || '').toLowerCase()); },
  fromWarning() { const w = this.wayOf(), e = this.edit, at = v => (v || '').split('@')[1] || ''; if (w.from === 'domain' && e.from && (e.user || '').includes('@') && at(e.from).toLowerCase() !== at(e.user).toLowerCase()) return 'The From address must be on ' + at(e.user) + ', or the email can’t be signed.'; return ''; },
  async dns_() { this.busy = true; try { this.dns = await this.api('GET', '/delivery/dns'); } catch (e) { this.toast(e.message, true); } finally { this.busy = false; } },
  shut(saved = false) {
    if (!saved && (this.busy || (this.unsaved && !window.confirm('Discard your unsaved integration settings?')))) return;
    this.unsaved = '';
    if (this.edit) { this.edit.password = ''; this.edit.key = ''; }
    this.edit = null; backTo(this.opener);
  },
  async put(body, done) { if (!await this.ask('Change this for every hotel?', 'It is used for all hotels at once.', 'Change')) return; if (body.channel === 'email' && this.wayOf().from === 'user') body = { ...body, from: body.user }; const r = await this.act('/delivery', body, done); if (r) { this.d = r; if (this.edit) this.shut(true); this.dns = null; } },
  async send(ch) {
    const to = this.test[ch] || '', where = ch === 'telegram' ? 'Telegram chat ' + this.d.chat : ch === 'email' ? this.me.email : to;
    if (!await this.ask('Send one real test message?', 'To ' + where + (ch === 'sms' || ch === 'whatsapp' ? '. You pay for it like any other message.' : '.'), 'Send')) return;
    await this.act('/delivery/test', { channel: ch, to: ch === 'sms' || ch === 'whatsapp' ? to : '', template: ch === 'whatsapp' ? this.test.template || '' : '' }, 'Sent. Check that it arrived');
  } }; }

// T116: SMS, email or both for a new hotel's codes
function signupChecks() { return { c: null,
  async init() { try { this.c = await this.api('GET', '/signup-checks'); } catch (e) { this.toast(e.message, true); } },
  async save() {
    const phone = this.c.telegram && this.c.sms ? 'a phone code via Telegram or an available SMS provider' : 'an SMS code';
    const what = this.c.sms ? phone + (this.c.email ? ' and an email code' : '') : 'an email code only';
    if (!await this.ask('New hotels will need ' + what + '. Change it?', 'It applies to every sign-up from now. Sign-ups already past the code carry on.', 'Change')) return;
    const r = await this.act('/signup-checks', { sms: this.c.sms, email: this.c.email, telegram: !!(this.c.sms && this.c.telegram) }, 'Saved. New sign-ups use it now');
    if (r) this.c = r;
  } }; }

// ---- admin accounts and my sign-in ----
function admins() { return { ...feed(() => '/admins'), email_: '', role: 'support', link: null, where: null,
  async add() { const r = await this.act('/admins', { email: this.email_, role: this.role }, 'Account made'); if (r) { this.link = { who: this.email_, ...r }; this.email_ = ''; this.reload(); } },
  async turn(a, action, extra) {
    const t = { off: ['Switch this account off?', a.email + ' is signed out now and can’t sign in again until you switch it on.', 'Switch off', true], on: ['Switch this account on?', a.email + ' can sign in again with the same password.', 'Switch on'], signout: ['Sign out everywhere?', a.email + ' must sign in again on every device.', 'Sign out'], reset: ['Make a password link?', 'You get a link to give to ' + a.email + '. It works once, for an hour.', 'Make the link'], role: ['Change what this person may do?', a.email + ' becomes ' + ROLES[(extra || {}).role] + ' and must sign in again.', 'Change'] }[action];
    if (await this.ask(...t)) { const r = await this.act('/admins/' + a.id, { action, ...extra }, 'Saved'); if (r && r.link) this.link = { who: a.email, ...r }; }
    this.reload();
  },
  async devices(a) { try { this.where = { who: a.email, list: await this.api('GET', '/sessions?admin=' + a.id) }; } catch (e) { this.toast(e.message, true); } } }; }
function account() { return { ...feed(() => '/sessions'), mfa: null, code_: '',
  async end(body) { if (await this.act('/sessions/end', body, 'Signed out')) this.reload(); },
  async startMFA() { const r = await this.act('/mfa/start', {}, 'Type the key into your app'); if (r) this.mfa = r; },
  async confirmMFA() { if (await this.act('/mfa/confirm', { code: this.code_ }, 'Done. You need the app each time you sign in')) { this.mfa = null; this.code_ = ''; this.me.mfa = true; } } }; }

// ---- small parts used in the page ----
document.addEventListener('alpine:init', () => {
  // x-window: a window over the page, with the keyboard kept inside it.
  Alpine.directive('window', (el, { expression }, { evaluate, cleanup }) => {
    Alpine.nextTick(() => { if (el.isConnected && !el.open) el.showModal(); });
    const no = e => { e.preventDefault(); evaluate(expression); }, out = e => { if (e.target === el) evaluate(expression); };
    el.addEventListener('cancel', no); el.addEventListener('mousedown', out);
    cleanup(() => { if (el.open) el.close(); });
  });
});
