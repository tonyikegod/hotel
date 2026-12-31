// The app's frame (T53): the menu, "What do you want to do?" home tiles,
// the search box, the confirm dialog and paging for long lists.
// Everything here is decided by permissions (has), never by role name.
function shellPage() {
  // The menu, in sections. A link shows when show() is true for this person.
  // views: the screens that light the link up.
  const MENU = [
    { sec: '', items: [
      { href: 'home', label: a => ({ admin: 'Overview', desk: 'Front desk', cash: 'Cashier', clean: 'Housekeeping' })[a.dashKind()] || 'Home', icon: 'home', views: ['home'], show: () => true },
    ] },
    { sec: 'Front desk', items: [
      { href: 'today', label: "Today's guests", icon: 'checkin', show: a => a.has('desk.today') },
      { href: 'new', label: 'New booking', icon: 'plus', show: a => a.has('booking.manage') },
      { href: 'bookings', label: 'Bookings', icon: 'list', views: ['bookings', 'booking'], show: a => a.has('booking.view') },
      { href: 'calendar', label: 'Calendar', icon: 'calendar', show: a => a.has('booking.view') },
      { href: 'groups', label: 'Groups', icon: 'users', views: ['groups', 'group'], show: a => a.has('booking.manage') },
      { href: 'guests', label: 'Guests', icon: 'user', views: ['guests', 'guest'], show: a => a.has('guest.manage') },
      { href: 'guesthelp', label: a => 'Guest help' + (a.status.guest_help ? ' (' + a.status.guest_help + ')' : ''), icon: 'help', show: a => a.has('guest.help') },
      { href: 'register', label: 'Guest register', icon: 'shield', show: a => a.has('guest.register') },
      { href: 'parking', label: 'Parking', icon: 'car', show: a => a.has('parking.manage') },
    ] },
    { sec: 'Rooms & cleaning', items: [
      { href: 'rooms', label: 'Rooms', icon: 'rooms', show: a => a.has('rooms.view') },
      { href: 'hk', label: a => a.has('housekeeping.assign') ? 'Cleaning' : 'My rooms', icon: 'broom', show: a => a.has('housekeeping.work') },
      { href: 'maintenance', label: 'Repairs', icon: 'wrench', show: a => a.has('maintenance.report') || a.has('maintenance.manage') },
      { href: 'power', label: 'Room power', icon: 'power', show: a => (a.has('power.view') || a.has('power.cleaning')) && a.status.power_control },
    ] },
    { sec: 'Bar & kitchen', items: [
      { href: 'pos', label: 'Bar & restaurant', icon: 'glass', show: a => a.has('pos.sell') },
      { href: 'kitchen', label: 'Kitchen', icon: 'food', show: a => a.has('kitchen.work') || a.has('roomservice.dispatch') || a.has('kitchen.report') },
    ] },
    { sec: 'Store', items: [
      { href: 'stock', label: a => a.has('stock.manage') ? 'Stock' : 'Ask the store', icon: 'box', show: a => a.has('stock.manage') || a.has('stock.request') },
    ] },
    { sec: 'Money', items: [
      { href: 'bills', label: 'Guest bills', icon: 'cash', show: a => a.has('folio.post') },
      { href: 'receipts', label: 'Receipts', icon: 'receipt', show: a => a.has('folio.post') },
      { href: 'shifts', label: 'Cash shift', icon: 'money', show: a => a.has('shift.own') },
      { href: 'invoices', label: 'Invoices', icon: 'list', show: a => a.has('invoice.manage') },
      { href: 'expenses', label: 'Expenses', icon: 'money', show: a => a.has('expense.record') },
      { href: 'close', label: 'Close the day', icon: 'clock', show: a => a.has('dayclose.run') },
    ] },
    { sec: 'Reports', items: [
      { href: 'reports', label: 'Reports', icon: 'chart', show: a => a.has('report.view') },
      { href: 'accounts', label: 'Accounts', icon: 'list', show: a => a.has('report.view') },
      { href: 'audit', label: 'Activity log', icon: 'list', show: a => a.has('audit.view') },
    ] },
    { sec: 'Setup', items: [
      { href: 'setup', label: 'Setup', icon: 'gear', show: a => a.has('settings.manage') || a.has('staff.manage') || a.has('rates.manage') },
      { href: 'content', label: 'Booking page', icon: 'photo', show: a => a.has('content.manage') },
      { href: 'computer', label: 'Hotel PC', icon: 'pc', show: a => a.status.mode === 'edge' && a.has('computer.view') },
    ] },
  ];
  // The handbook section for each screen (the "?" button).
  const HELP = { home: 'start', today: 'desk', new: 'desk', bookings: 'desk', booking: 'desk', calendar: 'desk', groups: 'desk',
    guests: 'desk', guest: 'desk', guesthelp: 'desk', register: 'desk', parking: 'desk', bills: 'cash', receipts: 'cash', invoices: 'cash', close: 'cash', shifts: 'cash', expenses: 'cash',
    rooms: 'clean', hk: 'clean', maintenance: 'clean', power: 'power', pos: 'food', kitchen: 'food', stock: 'store',
    reports: 'reports', accounts: 'reports', audit: 'team', setup: 'team', content: 'team', computer: 'backup' };
  const TITLES = { home: 'Home', booking: 'Booking', guest: 'Guest', group: 'Group' };

  return {
    menuOpen: false, userOpen: false,
    find: { q: '', open: false, busy: false, guests: [], bookings: [], rooms: [], sel: -1, phone: false }, findTimer: null,
    homeData: { today: null, board: null, bills: null, tasks: null }, dashPageNo: 1, dashReady: false,
    homeFailed: [], homeGood: {}, homeAt: '', shiftErr: false,
    ask: null, // the confirm dialog: { title, body, yes, danger, resolve }

    shellInit() {
      // follow the device's light/dark setting until the person picks one
      if (!localStorage.getItem('hms_theme') && window.matchMedia) {
        matchMedia('(prefers-color-scheme: dark)').addEventListener('change', e => {
          if (localStorage.getItem('hms_theme')) return;
          this.theme = e.matches ? 'dark' : 'light';
          document.documentElement.dataset.theme = this.theme;
        });
      }
    },

    // ---- menu ----
    navMenu() {
      return MENU.map(s => ({ sec: s.sec, items: s.items.filter(i => i.show(this))
        .map(i => ({ ...i, text: typeof i.label === 'function' ? i.label(this) : i.label })) }))
        .filter(s => s.items.length);
    },
    // A screen this person has no menu item for (an old link, a shared address):
    // the server refuses its data anyway, so show their own first screen.
    mayOpen(view) {
      const on = MENU.flatMap(s => s.items).filter(i => (i.views || [i.href]).includes(view));
      return !on.length || on.some(i => i.show(this));
    },
    navOn(i) { return (i.views || [i.href]).includes(this.view); },
    title() {
      for (const s of MENU) for (const i of s.items) if (this.navOn(i)) return typeof i.label === 'function' ? i.label(this) : i.label;
      return TITLES[this.view] || this.hotel;
    },
    helpLink() { return 'help/#' + (HELP[this.view] || 'start'); },
    // The phone's bottom bar: the three places this person works, then More.
    shortcuts() {
      const bar = { admin: [['home', 'Home', 'home'], ['rooms', 'Rooms', 'bed'], ['bookings', 'Bookings', 'calendar']],
        desk: [['home', 'Desk', 'home'], ['rooms', 'Rooms', 'bed'], ['bookings', 'Bookings', 'calendar']],
        cash: [['home', 'Cashier', 'home'], ['bills', 'Bills', 'cash'], ['receipts', 'Receipts', 'receipt']],
        clean: [['home', 'Tasks', 'home'], ['rooms', 'Rooms', 'bed'], ['maintenance', 'Faults', 'wrench']] }[this.dashKind()];
      const may = new Set(this.navMenu().flatMap(s => s.items.map(i => i.href)));
      const out = (bar || [['home', 'Home', 'home']]).filter(b => may.has(b[0])).map(([href, text, icon]) => ({ href, text, icon }));
      if (!bar) for (const j of this.jobs()) if (out.length < 3 && !out.some(o => o.href === j.href)) out.push({ href: j.href, text: j.short || j.title, icon: j.icon });
      return out;
    },
    // The signed-in person's role, for display only. A hotel's own role has
    // its own name.
    myRole() {
      if (this.me && this.me.role_name) return this.me.role_name;
      const r = this.me && this.me.role || '';
      return { admin: 'Admin', frontdesk: 'Front desk', housekeeping: 'Housekeeping', pos: 'Bar and restaurant', kitchen: 'Kitchen', store: 'Store' }[r] || label(r);
    },
    initials() { return ((this.me && (this.me.full_name || this.me.username)) || '?').split(/\s+/).map(w => w[0]).slice(0, 2).join('').toUpperCase(); },

    // ---- home: "What do you want to do?" ----
    // Each part of Home is loaded on its own. A part that fails keeps what it
    // showed before, marked as old with the time it was last right, and never
    // turns into a zero: "0 rooms to clean" must mean there are none (T92).
    async loadHome(quiet) {
      const k = this.dashKind(), prev = this.homeData;
      const get = (want, path) => want ? this.api('GET', path).then(d => ({ d }), e => ({ e })) : Promise.resolve({ d: null });
      const [today, board, bills, tasks] = await Promise.all([
        get(this.has('desk.today'), '/today'),
        get(this.has('rooms.view'), '/board'),
        get(k === 'cash', '/bills?size=8&page=' + this.dashPageNo),
        get(k === 'clean', '/hk/tasks?date=' + this.today),
        this.loadShiftNow(),
      ]);
      const got = { today, board, bills, tasks }, data = {}, failed = [], now = new Date().toISOString();
      for (const [key, r] of Object.entries(got)) {
        if (r.e) { failed.push(key); data[key] = prev[key]; } else { data[key] = r.d; if (r.d) this.homeGood[key] = now; }
      }
      if (this.shiftErr) failed.push('shift');
      this.homeData = data; this.homeFailed = failed;
      if (!failed.length) this.homeAt = now;
      this.buildDash(); this.dashReady = true;
      if (quiet) return;
      if (this.has('report.view')) this.loadTrend(); // the 30-night charts on Home
    },
    // What Home could not refresh, in plain words, with how old the rest is.
    homeProblem() {
      const f = this.homeFailed; if (!f.length) return '';
      const word = { today: "today's guests and figures", board: 'room status', bills: 'guest bills', tasks: 'your cleaning list', shift: 'your cash shift' };
      const parts = f.map(k => word[k]), list = parts.length > 1 ? parts.slice(0, -1).join(', ') + ' and ' + parts[parts.length - 1] : parts[0];
      const old = f.filter(k => k !== 'shift' && this.homeData[k]).map(k => this.homeGood[k]).sort()[0];
      return 'Could not load ' + list + (this.lost ? ': no connection to ' + this.serverName() + '.' : '.') +
        (old ? ' What you see was correct at ' + fmtTime(old) + '.' : ' Numbers that depend on it show a dash, not a guess.');
    },
    greeting() {
      const h = +new Intl.DateTimeFormat('en-GB', { hour: 'numeric', hour12: false, timeZone: 'Africa/Lagos' }).format(new Date());
      const name = ((this.me && (this.me.full_name || this.me.username)) || '').split(/\s+/)[0];
      return (h < 12 ? 'Good morning' : h < 17 ? 'Good afternoon' : 'Good evening') + (name ? ', ' + name : '');
    },
    // Room counts from the room board, or null when it could not be loaded.
    roomCounts() {
      const b = this.homeData.board; if (!b) return null;
      const c = { free: 0, dirty: 0, dnd: 0, ooo: 0, toclean: 0, ready: 0, kept: 0 };
      for (const r of b) {
        if (r.state === 'out_of_order') c.ooo++;
        else if (r.state === 'vacant' && ['clean', 'inspected'].includes(r.hk_status)) c.free++;
        if (this.roomIs(r, 'ready')) { c.ready++; if (r.state === 'arriving') c.kept++; }
        if (['dirty', 'cleaning'].includes(r.hk_status) && r.state !== 'out_of_order') c.toclean++;
        if (r.hk_status === 'dirty' && r.state !== 'out_of_order') c.dirty++;
        if (r.dnd) c.dnd++;
      }
      return c;
    },
    // jobs: the tiles, in order of how often each is needed. Up to 8.
    jobs() {
      const t = this.homeData.today, c = this.roomCounts(), out = [];
      const n = (k, one, many) => k === 1 ? '1 ' + one : k + ' ' + many;
      const arriving = t ? t.arrivals.filter(b => b.status !== 'checked_in' && b.status !== 'cancelled').length : null;
      const leaving = t ? t.departures.filter(b => b.status === 'checked_in').length : null;
      const add = (ok, j) => { if (ok && out.length < 8) out.push(j); };
      add(this.has('desk.today') && this.has('booking.manage'), { href: 'today', title: 'Check in', short: 'Check in', icon: 'checkin',
        note: arriving === null ? "Today's arrivals" : arriving ? n(arriving, 'guest arriving today', 'guests arriving today') : 'No one else arriving today' });
      add(this.has('booking.manage'), { href: 'new', title: 'Walk-in / New booking', short: 'Booking', icon: 'plus', note: 'Book a room and check in' });
      const owe = t && t.owing; // T57: who owes, without opening every bill
      add(this.has('folio.post') && this.has('desk.today'), { href: 'bills', title: 'Take payment', short: 'Payment', icon: 'cash',
        note: owe ? (owe.count ? n(owe.count, 'guest owes ', 'guests owe ') + naira(owe.kobo) : 'No guest in the hotel owes money')
          : t ? n(t.in_house, 'guest in house', 'guests in house') : 'For a guest in the hotel' });
      add(this.has('desk.today') && this.has('booking.manage'), { href: 'today', title: 'Check out', short: 'Check out', icon: 'checkout',
        note: leaving === null ? "Today's departures" : leaving ? n(leaving, 'guest leaving today', 'guests leaving today') : 'No one else leaving today' });
      add(this.has('rooms.view') && (this.has('desk.today') || !this.has('housekeeping.work')), { href: 'rooms', title: 'Rooms', short: 'Rooms', icon: 'rooms',
        note: this.homeData.board ? n(c.ready, 'room ready', 'rooms ready') + ' · ' + c.dirty + ' to clean' : 'Every room today' });
      add(this.has('housekeeping.work') && !this.has('desk.today'), { href: 'hk', title: 'My rooms', short: 'My rooms', icon: 'broom',
        note: this.homeData.board ? c.dirty + ' to clean' + (c.dnd ? ' · ' + c.dnd + ' do not disturb' : '') : 'Rooms to clean' });
      add(this.has('parking.manage'), { href: 'parking', title: 'Parking', short: 'Parking', icon: 'car', note: 'Cars in and out' });
      add(this.has('pos.sell'), { href: 'pos', title: 'New order', short: 'Order', icon: 'glass',
        note: t && t.open_orders ? n(t.open_orders, 'order open', 'orders open') : 'Bar, restaurant and tables' });
      add(this.has('roomservice.dispatch'), { href: 'kitchen', title: 'Ready to serve', short: 'Ready', icon: 'food', note: 'Food ready and room service' });
      add(this.has('kitchen.work') && !this.has('pos.sell'), { href: 'kitchen', title: 'Kitchen', short: 'Kitchen', icon: 'fire', note: 'Orders to cook' });
      add(this.has('stock.manage'), { href: 'stock', title: 'Store', short: 'Store', icon: 'box',
        note: t && t.low_stock ? n(t.low_stock, 'item running low', 'items running low') : 'Requests, deliveries and counts' });
      add(this.has('shift.own'), { href: 'shifts', title: 'Cash shift', short: 'Shift', icon: 'money', note: 'Open or close your shift' });
      add(this.has('maintenance.report') && (this.has('housekeeping.work') && !this.has('desk.today') || out.length < 2),
        { href: 'maintenance', title: 'Report a fault', short: 'Faults', icon: 'wrench', note: 'Something broken in a room' });
      add(this.has('stock.request') && !this.has('stock.manage'), { href: 'stock', title: 'Ask the store', short: 'Store', icon: 'box', note: 'Request supplies' });
      add(this.has('report.view'), { href: 'reports', title: 'Reports', short: 'Reports', icon: 'chart', note: 'Money and rooms by day' });
      return out;
    },
    // Things a manager should know about now, with what to do.
    alerts() {
      const t = this.homeData.today, s = this.status, out = [];
      if (!this.has('desk.today') && !this.has('settings.manage')) return out; // only for people who can act on them
      if (s.mode === 'edge' && s.paired && s.online === false) out.push({ cls: 'bad', text: 'No internet. The desk still works; guests cannot book online until it is back.' });
      if (s.mode === 'edge' && !s.paired) out.push({ cls: '', text: 'This hotel PC is not connected to ghms.ng, so guests cannot book online.' });
      if (t && t.overstays && t.overstays.length) out.push({ cls: '', href: 'today', link: 'See who', text: (t.overstays.length === 1 ? '1 guest is' : t.overstays.length + ' guests are') + ' past check-out time.' });
      if (t && t.low_stock && this.has('stock.manage')) out.push({ cls: 'info', href: 'stock', link: 'Open the store', text: (t.low_stock === 1 ? '1 item is' : t.low_stock + ' items are') + ' running low.' });
      if (t && t.out_of_order) out.push({ cls: 'info', href: 'rooms', link: 'See rooms', text: (t.out_of_order === 1 ? '1 room is' : t.out_of_order + ' rooms are') + ' out of order.' });
      return out;
    },

    // ---- search: "Find a guest, room or booking code" ----
    canFind() { return this.has('booking.view') || this.has('guest.manage') || this.has('rooms.view'); },
    findInput() {
      clearTimeout(this.findTimer);
      const q = this.find.q.trim();
      this.find.open = true; this.find.sel = -1;
      if (q.length < 2 || this.findJob(q).job) { this.find.busy = false; if (this.findJob(q).job) { this.find.guests = []; this.find.bookings = []; this.find.rooms = []; return; } this.find.guests = []; this.find.bookings = []; this.find.rooms = this.findRooms(q); return; }
      this.findTimer = setTimeout(() => this.findRun(q), 250);
    },
    findRooms(q) {
      if (!q || !this.has('rooms.view')) return [];
      const b = this.homeData.board || this.board || [];
      return b.filter(r => String(r.number).toLowerCase().startsWith(q.toLowerCase())).slice(0, 5);
    },
    async findRun(q) {
      this.find.busy = true;
      if (this.has('rooms.view') && !(this.homeData.board || []).length && !(this.board || []).length)
        this.homeData.board = await this.api('GET', '/board').catch(() => []);
      const [bookings, guests] = await Promise.all([
        this.has('booking.view') ? this.api('GET', '/bookings/search?limit=6&q=' + encodeURIComponent(q)).catch(() => []) : [],
        this.has('guest.manage') ? this.api('GET', '/guests?limit=5&q=' + encodeURIComponent(q)).catch(() => []) : [],
      ]);
      if (this.find.q.trim() !== q) return; // the person typed on
      this.find.bookings = (bookings || []).slice(0, 6);
      this.find.guests = (guests || []).slice(0, 5);
      this.find.rooms = this.findRooms(q);
      this.find.busy = false;
    },
    // Rooms, bookings and guests found; desk.js puts what can be done before them.
    foundHits() {
      const f = this.find;
      return [
        ...f.rooms.map(r => ({ key: 'r' + r.id, icon: 'bed', text: 'Room ' + r.number, sub: r.current && r.current.guest ? r.current.guest : this.roomWord(r),
          go: () => r.current && this.has('booking.view') ? this.go('booking', r.current.ref) : this.go('rooms') })),
        ...f.bookings.map(b => ({ key: 'b' + b.id, icon: 'list', text: ((b.guest && b.guest.name) || b.guest) + (b.room_number ? ' · room ' + b.room_number : ''), sub: 'Booking code ' + b.ref + ' · ' + fmtDate(b.check_in) + ' to ' + fmtDate(b.check_out),
          go: () => this.go('booking', b.ref) })),
        ...f.guests.map(g => ({ key: 'g' + g.id, icon: 'user', text: g.name, sub: g.phone || g.email || 'Guest', go: () => this.go('guest', g.id) })),
      ];
    },
    // A room's state in plain words (docs/ui-words.md).
    roomWord(r) {
      if (r.state === 'out_of_order') return 'Out of order';
      if (r.state === 'arriving') return 'Guest arriving today';
      if (r.state === 'due_out') return 'Leaving today';
      if (r.state === 'occupied') return 'Guest in the room';
      return r.hk_status === 'dirty' ? 'Needs cleaning' : 'Room ready';
    },
    findKey(e) {
      const hits = this.findHits();
      if (e.key === 'ArrowDown') { e.preventDefault(); this.find.sel = Math.min(hits.length - 1, this.find.sel + 1); }
      else if (e.key === 'ArrowUp') { e.preventDefault(); this.find.sel = Math.max(0, this.find.sel - 1); }
      else if (e.key === 'Enter') { const h = hits[Math.max(0, this.find.sel)]; if (h) { e.preventDefault(); this.findPick(h); } }
      else if (e.key === 'Escape') this.findClose();
    },
    findPick(h) { this.findClose(); h.go(); },
    findClose() { this.find.open = false; this.find.phone = false; this.find.q = ''; },
    findPhone() { this.find.phone = true; this.$nextTick(() => { const el = document.getElementById('find-q'); if (el) el.focus(); }); },

    // ---- words shared by the front desk screens (docs/ui-words.md) ----
    plural(n, one, many) { return n + ' ' + (n === 1 ? one : many); },
    nightsText(b) { return this.plural(nights(b.check_in, b.check_out), 'night', 'nights'); },
    // A booking's status as word + icon + colour class.
    bs(s) {
      return ({ hold: { t: 'Waiting for payment', i: 'clock', c: 'warn' }, confirmed: { t: 'Booked', i: 'calendar', c: 'info' },
        checked_in: { t: 'In the hotel', i: 'bed', c: 'good' }, checked_out: { t: 'Left', i: 'checkout', c: '' },
        cancelled: { t: 'Cancelled', i: 'x', c: 'bad' }, no_show: { t: 'No-show', i: 'alert', c: 'bad' } })[s] || { t: label(s), i: 'list', c: '' };
    },
    arriving() { return this.dash ? this.dash.arrivals.filter(b => b.status !== 'checked_in' && b.status !== 'cancelled') : []; },
    leaving() { return this.dash ? this.dash.departures.filter(b => b.status === 'checked_in') : []; },
    inHotel() { return (this.board || []).filter(r => r.current && r.current.status === 'checked_in').sort((a, b) => String(a.number).localeCompare(String(b.number), undefined, { numeric: true })); },

    // ---- confirm: a calm dialog (a sheet on phones) instead of the browser's box ----
    // await this.confirmAsk('Check out room 104?', { body, yes: 'Check out', danger: true })
    // With input: 'Why?' it asks for a line of text and resolves to it ('' allowed
    // unless required), or false when the person cancels.
    confirmAsk(title, opts = {}) {
      return new Promise(resolve => { this.ask = { title, body: opts.body || '', yes: opts.yes || 'Yes', no: opts.no || 'Cancel', danger: !!opts.danger,
        input: opts.input || '', required: !!opts.required, value: '', resolve }; });
    },
    askDone(ok) { const a = this.ask; this.ask = null; if (a) a.resolve(ok && a.input ? a.value.trim() : ok); },

  };
}

// Small reusable pieces, so screens repeat less markup (T53):
//   <i x-icon="plus"></i>                     an icon from icons.svg
//   <span x-status="b.status"></span>         a booking status: word + icon + colour
//   <div class="pager" x-pager="['guests', guestList]"></div>   Previous · Page 2 of 5 · Next
//   <nav x-scrollfade>                        fades the edge that has more to scroll to
//   <input type="date" x-model="d" x-date>    writes "Mon 14 Dec" under the field, whatever the phone's language
document.addEventListener('alpine:init', () => {
  Alpine.directive('date', (el, {}, { evaluateLater, effect }) => {
    const model = [...el.attributes].find(a => a.name.startsWith('x-model'));
    if (!model) return;
    const get = evaluateLater(model.value), hint = document.createElement('span');
    hint.className = 'datehint'; hint.id = 'dh' + Math.random().toString(36).slice(2, 8);
    el.setAttribute('aria-describedby', hint.id); el.after(hint);
    effect(() => get(v => { hint.textContent = v ? fmtDate(v) : ''; }));
  });
  // <table x-cards>: on a phone each row is a card, so nothing is pushed
  // sideways (T236). Every cell gets its column's name, and empty ones a mark.
  Alpine.directive('cards', (el, {}, { cleanup }) => {
    let due = 0;
    const mark = () => {
      due = 0;
      const heads = [...el.querySelectorAll('th')].map(h => h.textContent.trim());
      for (const tr of el.rows) if (!tr.querySelector('th')) { let at = 0; [...tr.cells].forEach((td, n) => {
        const i = at; at += td.colSpan; // a total can stand under several headings
        if (heads[i] && (i || tr.querySelector('.title'))) td.dataset.label = heads[i];
        td.classList.toggle('none', (i > 0 || !!tr.querySelector('.title')) && !td.matches('.title') && !td.querySelector('button,input,svg') && ['', '—'].includes(td.textContent.trim()));
        if (tr.classList.contains('click') && !n) tr.tabIndex = 0;
      }); }
    };
    const look = new MutationObserver(() => { due ||= requestAnimationFrame(mark); });
    el.classList.add('cards'); look.observe(el, { childList: true, subtree: true, characterData: true }); mark();
    el.addEventListener('keydown', e => { if (e.key === 'Enter' && e.target.matches('tr.click')) e.target.click(); });
    cleanup(() => look.disconnect());
  });
  Alpine.directive('scrollfade', el => {
    const mark = () => {
      el.classList.toggle('more-up', el.scrollTop > 2);
      el.classList.toggle('more-down', el.scrollTop + el.clientHeight < el.scrollHeight - 2);
    };
    el.addEventListener('scroll', mark, { passive: true });
    new ResizeObserver(mark).observe(el);
    new MutationObserver(mark).observe(el, { childList: true, subtree: true });
  });
  const svg = name => '<svg class="i" aria-hidden="true"><use href="icons.svg#' + name + '"/></svg>';
  Alpine.directive('icon', (el, { expression }) => { el.innerHTML = svg(expression); });
  Alpine.directive('status', (el, { expression }, { evaluateLater, effect }) => {
    const get = evaluateLater(expression), app = Alpine.$data(el);
    effect(() => get(s => { const b = app.bs(s); el.className = 'chip ' + b.c; el.innerHTML = svg(b.i); el.append(b.t); }));
  });
});
