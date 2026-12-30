// The four dashboards (T87): hotel overview, front desk, cashier and
// housekeeping, plus the cashier's bills and receipts. One layout, filled by
// what the person may do (has), never by role name. Every number comes from
// the hotel's records; nothing here is a sample.
function dashPage() {
  const tap = () => (window.crypto && crypto.randomUUID ? crypto.randomUUID() : Date.now().toString(36) + Math.random().toString(36).slice(2));
  return {
    dv: null, shiftNow: undefined, syncOpen: false, lastSynced: '',
    bills: null, billQ: '', billOwing: true, billPage: 1, billTimer: null, billGen: 0,
    pays: null, payQ: '', payPage: 1, payTimer: null, payGen: 0,
    tap,

    // Which dashboard: by permissions. '' is the tiles other jobs start from.
    dashKind() {
      if (this.has('report.view') && this.has('desk.today')) return 'admin';
      if (this.has('desk.today') && this.has('booking.manage')) return 'desk';
      if (this.has('folio.post')) return 'cash';
      if (this.has('housekeeping.work') && this.has('rooms.view')) return 'clean';
      return '';
    },
    async loadShiftNow() {
      if (!this.has('shift.own')) { this.shiftNow = undefined; return; }
      // If the hotel server can't say, the shift is unknown: never "No shift
      // open", which would tell a cashier something that may be false.
      const r = await this.api('GET', '/shifts/current').catch(() => undefined);
      if (r) { this.shiftNow = r.shift; this.shiftErr = false; } else this.shiftErr = true;
    },
    billPages() { return this.bills && { ...this.bills, go: p => { this.billPage = p; this.loadBills(); } }; },
    payPages() { return this.pays && { ...this.pays, go: p => { this.payPage = p; this.loadPays(); } }; },
    shiftText() { return this.shiftErr ? 'Shift not checked' : this.shiftNow ? 'Shift open since ' + fmtTime(this.shiftNow.opened_at) : 'No shift open'; },
    // A figure that could not be loaded: a dash and the reason, never 0.
    unknown(l, href, money) { return { l, v: '—', s: 'Could not load', href, money, unknown: true }; },

    // ---- what the dashboard shows ----
    buildDash() {
      const k = this.dashKind();
      this.dv = k === 'admin' ? this.dashAdmin() : k === 'desk' ? this.dashDesk() : k === 'cash' ? this.dashCash() : k === 'clean' ? this.dashClean() : null;
      if (this.dv) this.dv.more = this.jobs().filter(j => !this.dv.quick.concat(this.dv.primary || []).some(q => q.text === j.title || q.same === j.title)).slice(0, 6);
    },
    n(v, one, many) { return v + ' ' + (v === 1 ? one : many); },
    guestRows(t, act) {
      const row = (b, text, cls, btn) => ({ key: text + b.ref, href: 'booking/' + b.ref, main: b.guest.name, room: 'Room ' + b.room_number, type: b.room_type,
        note: 'To ' + fmtDate(b.check_out), note2: this.nightsText(b), chip: text, cls, ref: b.ref, btn: act ? btn : '', say: b.guest.name + ', room ' + b.room_number });
      const wait = t.arrivals.map(b => row(b, ...((c => c ? [c.short, c.cls] : [b.check_in < t.date ? 'Late' : 'Arriving', 'warn'])(this.roomChip(b))), this.has('booking.manage') ? 'Check in' : ''));
      const out = t.departures.map(b => row(b, t.overstays.includes(b.ref) ? 'Past check-out' : 'Leaving', 'warn', 'Check out'));
      const seen = new Set(t.departures.map(b => b.ref));
      const done = t.arrived.filter(b => !seen.has(b.ref)).map(b => row(b, b.status === 'checked_out' ? 'Left' : 'Checked in', b.status === 'checked_out' ? '' : 'good', ''));
      return out.filter(r => r.chip === 'Past check-out').concat(wait, out.filter(r => r.chip !== 'Past check-out'), done);
    },
    arrivalNums(t) {
      return [{ l: 'Arrivals today', v: t.arrivals.length + t.arrived.length, s: t.arrivals.length ? t.arrivals.length + ' still to check in' : t.arrived.length ? 'All checked in' : 'None booked', href: 'today' },
        { l: 'Departures today', v: t.departures.length + t.left_today, s: t.departures.length ? t.departures.length + ' still to check out' : t.left_today ? 'All checked out' : 'None due', href: 'today' }];
    },
    dashAdmin() {
      const t = this.homeData.today, c = this.roomCounts(); if (!t) return null;
      const pct = t.rooms ? Math.round(100 * t.in_house / t.rooms) : 0, side = [];
      const add = (ok, cls, b, s, href) => { if (ok) side.push({ key: b, cls, b, s, href }); };
      add(t.urgent_faults, 'bad', this.n(t.urgent_faults, 'urgent repair', 'urgent repairs'), 'See repairs', 'maintenance');
      add(t.overstays.length, 'warn', this.n(t.overstays.length, 'guest', 'guests') + ' past check-out time', 'See who', 'today');
      const toclean = c ? c.toclean : t.dirty, ooo = c ? c.ooo : t.out_of_order; // the board failed: today's own counts
      add(toclean, 'warn', this.n(toclean, 'room', 'rooms') + ' to clean', 'Give to housekeeping', 'hk');
      add(t.owing && t.owing.count, 'warn', t.owing && (this.n(t.owing.count, 'guest owes ', 'guests owe ') + naira(t.owing.kobo)), 'See bills', 'bills');
      add(t.online_holds, 'info', this.n(t.online_holds, 'online booking', 'online bookings') + ' waiting for payment', 'See bookings', 'bookings');
      add(t.open_faults > t.urgent_faults, 'info', this.n(t.open_faults - t.urgent_faults, 'other repair', 'other repairs') + ' open', 'See repairs', 'maintenance');
      add(ooo, 'bad', this.n(ooo, 'room', 'rooms') + ' out of order', 'See rooms', 'rooms');
      add(t.low_stock && this.has('stock.manage'), 'info', this.n(t.low_stock, 'item', 'items') + ' running low', 'Open the store', 'stock');
      return { title: 'Hotel overview', primary: { text: 'New booking', href: 'new', same: 'Walk-in / New booking' },
        nums: [{ l: 'Rooms in use', v: pct + '%', s: t.in_house + ' of ' + this.n(t.rooms, 'room', 'rooms'), href: 'rooms' }, ...this.arrivalNums(t),
          { l: 'Money received today', v: naira(t.payments_today_kobo), s: 'Rooms and bar', href: 'reports', money: true }],
        quick: [{ text: 'New booking', same: 'Walk-in / New booking', icon: 'plus', href: 'new' }, { text: 'Room status', same: 'Rooms', icon: 'bed', href: 'rooms' },
          { text: 'Money report', same: 'Reports', icon: 'chart', href: 'reports' }, { text: 'Manage staff', icon: 'users', href: 'setup/staff' }],
        main: { title: "Today's activity", sub: 'Arrivals and departures', all: 'today', cols: ['Guest', 'Room', 'Stay', 'Status'], rows: this.guestRows(t, false), empty: 'No one is arriving or leaving today.' },
        side: { title: 'Needs attention', items: side, empty: 'Nothing needs you right now.' } };
    },
    readiness(r) {
      if (r.state === 'out_of_order') return ['Out of order', 'bad'];
      if (r.current) return ['Guest still in the room', 'warn'];
      if (r.hk_status === 'dirty') return [r.given_to ? 'Being cleaned by ' + r.given_to : 'Needs cleaning', 'warn'];
      if (r.hk_status === 'cleaning') return ['Being cleaned', 'info'];
      return ['Ready for check-in', 'good'];
    },
    dashDesk() {
      const t = this.homeData.today, b = this.homeData.board || [], c = this.roomCounts(); if (!t) return null;
      const coming = b.filter(r => r.arrival), list = (coming.length ? coming : b.filter(r => r.state === 'vacant' && this.readiness(r)[1] === 'good'));
      const owe = t.owing, inHouse = owe ? (owe.count ? this.n(owe.count, 'owes ', 'owe ') + naira(owe.kobo) : 'Nobody owes money') : 'of ' + this.n(t.rooms, 'room', 'rooms');
      return { title: 'Front desk', primary: { text: 'New walk-in', href: 'new', same: 'Walk-in / New booking' },
        nums: [...this.arrivalNums(t), c ? { l: 'Rooms ready', v: c.ready, s: c.kept ? c.kept + ' for today’s arrivals' : 'Empty and clean', href: 'rooms' } : this.unknown('Rooms ready', 'rooms'),
          { l: 'Guests in the hotel', v: t.in_house, s: inHouse, href: owe && owe.count && this.has('folio.post') ? 'bills' : 'today' }],
        quick: [{ text: 'Check in', icon: 'checkin', href: 'today/arriving' }, { text: 'New walk-in', same: 'Walk-in / New booking', icon: 'plus', href: 'new' },
          { text: 'Check out', icon: 'checkout', href: 'today/leaving' }, { text: 'Find booking', icon: 'search', find: true }],
        main: { title: 'Arrivals and departures', sub: 'Those still to do come first', all: 'today', cols: ['Guest', 'Room', 'Stay', 'Status'], rows: this.guestRows(t, true), empty: 'No one is arriving or leaving today.' },
        side: { title: coming.length ? 'Rooms for today’s arrivals' : 'Rooms ready now', all: 'rooms', empty: c ? 'No room is ready yet.' : 'Could not load room status.',
          items: list.map(r => { const [s, cls] = this.readiness(r); return { key: r.id, cls, b: r.number + ' · ' + r.type_name, s, href: 'rooms/' + r.number }; }) } };
    },
    billChip(b) { return b.balance_kobo < 0 ? ['Owed to guest', 'info'] : b.balance_kobo === 0 ? ['Paid', 'good'] : b.paid_kobo > 0 ? ['Part paid', 'info'] : ['Not paid', 'warn']; },
    billRow(b) {
      const [chip, cls] = this.billChip(b);
      return { key: b.ref, href: 'booking/' + b.ref, main: b.guest, room: 'Room ' + b.room, type: b.status === 'checked_out' ? 'Left ' + fmtDate(b.check_out) : b.room_type,
        note: naira(Math.abs(b.balance_kobo)), money: true, chip, cls, btn: b.balance_kobo > 0 ? 'Take payment' : '', say: b.guest + ', room ' + b.room };
    },
    dashCash() {
      const b = this.homeData.bills; let s = this.shiftNow; if (!b) return null;
      const card = s ? s.pos_kobo + s.transfer_kobo : 0, cash = s ? s.cash_in_kobo - s.cash_out_kobo : 0;
      const off = this.shiftErr ? { v: '—', s: 'Could not check your shift', href: 'shifts', money: true, unknown: true } : { v: '—', s: 'No shift open', href: 'shifts', money: true };
      if (this.shiftErr) s = null; // an old shift figure could be wrong: show none
      return { title: 'Cashier and payments', primary: { text: 'Take payment', href: 'bills' },
        nums: [{ l: 'Taken this shift', ...(s ? { v: naira(cash + card + s.other_kobo), s: 'Less refunds', href: 'shifts', money: true } : off) },
          { l: 'Cash', ...(s ? { v: naira(cash), s: 'Before the float', href: 'shifts', money: true } : off) },
          { l: 'Card and transfer', ...(s ? { v: naira(card), s: 'As recorded', href: 'shifts', money: true } : off) },
          { l: 'Bills still to pay', v: b.owing, s: b.owing ? naira(b.owing_kobo) + ' owed' : 'Nothing owed', href: 'bills' }],
        quick: [{ text: 'Take payment', icon: 'cash', href: 'bills' }, { text: 'Find a bill', icon: 'search', href: 'bills/find' },
          { text: 'Print receipt', icon: 'receipt', href: 'receipts' }, { text: s ? 'Close shift' : 'Open shift', same: 'Cash shift', icon: 'money', href: 'shifts' }],
        main: { title: 'Guest bills', sub: 'Those who owe most come first', all: 'bills', cols: ['Guest', 'Room', 'Still to pay', 'Status'], rows: b.bills.map(x => this.billRow(x)), far: { page: b.page, total: b.total, size: b.size, go: p => { this.dashPageNo = p; this.loadHome(true); } }, empty: 'No guest bills are open.' },
        side: s ? { title: 'This shift', all: 'shifts', items: [
          { key: 'c', cls: 'info', b: 'Cash that should be in the drawer: ' + naira(s.expected_cash_kobo), s: 'Count it when you close', href: 'shifts' },
          { key: 'p', cls: 'good', b: 'Card (POS): ' + naira(s.pos_kobo), s: 'Check the card machine', href: 'shifts' },
          { key: 't', cls: 'warn', b: 'Transfers: ' + naira(s.transfer_kobo), s: 'Check the bank account', href: 'shifts' }] }
          : this.shiftErr ? { title: 'This shift', items: [{ key: 'o', cls: 'bad', b: 'Could not check your shift', s: 'Open Cash shift to see it, or try again', href: 'shifts' }] }
          : { title: 'This shift', items: [{ key: 'o', cls: 'warn', b: 'You have no shift open', s: 'Open your shift before you take money', href: 'shifts' }] } };
    },
    dashClean() {
      const b = this.homeData.board || [], mine = this.homeData.tasks; if (!mine) return null;
      const c = this.roomCounts(), at = id => b.find(r => r.id === id) || {}, has = new Set(mine.map(t => t.room_id));
      const high = r => !!(r && r.arrival);
      const word = { to_clean: ['To clean', 'warn'], cleaning: ['Cleaning', 'info'], done: ['To inspect', 'info'], inspected: ['Ready', 'good'] };
      const order = { cleaning: 0, to_clean: 1, done: 2, inspected: 3 };
      const jobs = mine.slice().sort((x, y) => order[x.status] - order[y.status] || high(at(y.room_id)) - high(at(x.room_id))).map(t => ({
        key: 't' + t.id, href: 'hk', main: 'Room ' + t.room_number, room: t.sent_back && t.status === 'to_clean' ? 'Sent back' : this.hkGuest(t), type: t.room_type, note: high(at(t.room_id)) ? 'High: guest arriving' : 'Normal priority',
        chip: t.dnd ? 'Do not disturb' : word[t.status][0], cls: t.dnd ? '' : word[t.status][1], task: t,
        btn: t.dnd ? '' : t.status === 'to_clean' ? 'Start' : t.status === 'cleaning' ? 'Done' : '', say: 'room ' + t.room_number }));
      const loose = b.filter(r => r.hk_status === 'dirty' && r.state !== 'out_of_order' && !has.has(r.id) && !r.dnd);
      const rest = loose.map(r => ({ key: 'r' + r.id, href: 'rooms/' + r.number, main: 'Room ' + r.number, room: r.given_to ? 'With ' + r.given_to : 'Not given out', type: r.type_name,
        note: high(r) ? 'High: guest arriving' : 'Normal priority', chip: 'To clean', cls: 'warn', btn: '' }));
      const first = b.filter(r => r.arrival && ['dirty', 'cleaning'].includes(r.hk_status)).map(r => ({ key: 'a' + r.id, cls: 'warn', b: 'Room ' + r.number + ' · guest arriving today', s: r.given_to ? 'With ' + r.given_to : 'Clean this one first', href: has.has(r.id) ? 'hk' : 'rooms/' + r.number }))
        .concat(mine.filter(t => t.sent_back && t.status === 'to_clean').map(t => ({ key: 's' + t.id, cls: 'bad', b: 'Room ' + t.room_number + ' · sent back', s: t.inspect_note, href: 'hk' })),
          b.filter(r => r.state === 'due_out').map(r => ({ key: 'd' + r.id, cls: 'info', b: 'Room ' + r.number + ' · guest leaving today', s: 'Clean when the room is empty', href: 'rooms/' + r.number })),
          b.filter(r => r.state === 'out_of_order').map(r => ({ key: 'o' + r.id, cls: 'bad', b: 'Room ' + r.number + ' · out of order', s: r.hk_note || 'See repairs', href: 'maintenance' })));
      const todo = mine.filter(t => !t.dnd && t.status === 'to_clean').length, now = mine.filter(t => t.status === 'cleaning').length;
      return { title: 'Housekeeping', primary: { text: 'My rooms', href: 'hk' },
        nums: [c ? { l: 'To clean', v: todo + loose.length, s: todo + ' given to you', href: 'hk' } : { l: 'To clean', v: todo, s: 'Given to you · other rooms not loaded', href: 'hk' },
          { l: 'Cleaning now', v: now, s: 'Your rooms', href: 'hk' },
          c ? { l: 'Rooms ready', v: c.ready, s: c.kept ? c.kept + ' for today’s arrivals' : 'Empty and clean', href: 'rooms' } : this.unknown('Rooms ready', 'rooms'),
          c ? { l: 'Out of order', v: c.ooo, s: 'Being repaired', href: 'maintenance' } : this.unknown('Out of order', 'maintenance')],
        quick: [{ text: 'Start cleaning', icon: 'broom', href: 'hk' }, { text: 'Mark room clean', icon: 'check', href: 'hk' }, { text: 'Report a fault', icon: 'wrench', href: 'maintenance/new' }, { text: 'All rooms', same: 'Rooms', icon: 'bed', href: 'rooms' }],
        main: { title: 'Rooms to clean', sub: 'Your rooms come first', all: 'hk', cols: ['Room', 'For', 'Priority', 'Status'], rows: jobs.concat(rest), empty: 'No rooms need cleaning right now.' },
        side: { title: 'Do these first', items: first, empty: c ? 'Nothing urgent.' : 'Could not load room status, so arrivals and repairs are not shown.' } };
    },
    async dashDo(r) {
      if (r.btn === 'Check in') { await this.checkIn(r.ref); return; }
      if (r.task) {
        if (r.btn === 'Start') { if (await this.run(() => this.api('POST', `/hk/tasks/${r.task.id}/start`), r.main + ': cleaning')) this.loadHome(); return; }
        this.hkWant = r.task.id; this.go('hk'); return;
      }
      location.hash = '#/' + r.href;
    },
    quickGo(q) { if (q.find) { if (window.innerWidth < 900) this.findPhone(); else document.getElementById('find-q').focus(); } else location.hash = '#/' + q.href; },

    // ---- guest bills (#/bills) ----
    async loadBills() {
      const gen = ++this.billGen, q = new URLSearchParams({ q: this.billQ.trim(), owing: this.billOwing ? '1' : '', page: this.billPage });
      const r = await this.run(() => this.api('GET', '/bills?' + q));
      if (r && gen === this.billGen) this.bills = r;
    },
    billFind() { clearTimeout(this.billTimer); this.billPage = 1; this.billTimer = setTimeout(() => this.loadBills(), 300); },
    // ---- payments taken, and their receipts (#/receipts) ----
    async loadPays() {
      const gen = ++this.payGen, q = new URLSearchParams({ q: this.payQ.trim(), page: this.payPage });
      const r = await this.run(() => this.api('GET', '/bill-payments?' + q));
      if (r && gen === this.payGen) this.pays = r;
    },
    payFind() { clearTimeout(this.payTimer); this.payPage = 1; this.payTimer = setTimeout(() => this.loadPays(), 300); },
    // Prints what is already recorded; it never adds anything to a bill.
    async printPayment(p, again) {
      const got = this.pays || (await this.api('GET', '/bill-payments?q=' + p.ref).catch(() => null)); // a cashier can't open the invoice settings
      const s = (got && got.receipt) || { header: '', footer: '', receipt_width: 80 };
      const f = await this.run(() => this.api('GET', '/bookings/' + p.ref));
      if (f) this.printDoc({ kind: 'payment', p, f, s, w: s.receipt_width, again }, 'margin: 0');
    },

    // ---- connection, in plain words ----
    sync() {
      const s = this.status, w = s.changes_waiting_upload || 0;
      if (this.lost) return { cls: 'bad', text: 'No connection', more: "This device can't reach " + this.serverName() + '. ' + this.lostHelp() };
      if (s.mode === 'cloud') return { cls: 'ok', text: 'Online', more: 'You are working on ghms.ng over the internet. Each thing you save is saved there at once.' };
      if (!s.mode) return { cls: '', text: 'Checking', more: 'Checking the connection.' };
      if (!s.paired) return { cls: 'warn', text: 'Not connected', more: 'This hotel computer is not connected to ghms.ng. Everything works here, but guests cannot book online.' };
      if (!s.online) return { cls: 'warn', text: 'Offline', more: 'No internet. Keep working: everything is saved on the hotel computer' + (w ? ', and ' + this.n(w, 'change', 'changes') + ' will be sent when it is back' : '') + '. Online booking is paused.' };
      if (s.link_error && this.has('computer.view')) return { cls: 'bad', text: 'Sync problem', more: 'Changes are saved here but not reaching ghms.ng: ' + s.link_error };
      if (w) return { cls: 'info', text: 'Sending ' + w, more: this.n(w, 'change is', 'changes are') + ' on the way to ghms.ng. They are already saved here.' };
      return { cls: 'ok', text: 'Synced', more: 'Everything is saved here and on ghms.ng. Online booking is ' + (s.online_booking_live ? 'on.' : 'off.') };
    },
  };
}

// A big amount on the home tiles stays on one line: one too wide for its
// tile is made a little smaller instead of breaking on a narrow phone.
(() => {
  const fit = () => document.querySelectorAll('.kpi b').forEach(v => {
    v.style.fontSize = '';
    let size = parseFloat(getComputedStyle(v).fontSize);
    while (v.scrollWidth > v.clientWidth + 1 && size > 13) { size -= 1; v.style.fontSize = size + 'px'; }
  });
  let frame = 0;
  const soon = () => { cancelAnimationFrame(frame); frame = requestAnimationFrame(fit); };
  addEventListener('DOMContentLoaded', () => new MutationObserver(soon).observe(document.body, { childList: true, characterData: true, subtree: true }));
  addEventListener('resize', soon);
})();
