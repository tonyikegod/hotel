// The desk without detours (T186): one box that finds a guest or a room and
// does the job ("out 204", "pay ada"), rooms that act where you tap them, and
// the one thing to do next on Home. Every action goes the same way as on its
// own screen, with the same questions, and shows only to people who may do it.
function deskPage() {
  // What a person may type for each job, longest first.
  // The pages in Accounts: address, name, other words for it, who may.
  const BOOKS = [
    ['statements', 'Profit and loss, balance sheet', 'statements money made report'], ['departments', 'Profit by department', 'bar restaurant rooms earn'], ['budget', 'Budget', 'plan'],
    ['companies', 'Companies that pay later', 'credit owe owing debt corporate', 'ledger.write'], ['suppliers', 'Suppliers and orders', 'bills purchase buy owe', 'ledger.write'],
    ['bank', 'Bank statements', 'reconcile match', 'ledger.write'], ['salaries', 'Salaries', 'wages payroll staff pay', 'payroll.manage'], ['stock', 'Stock value', 'store worth cost inventory'],
    ['equipment', 'Equipment and depreciation', 'generator assets'], ['journals', 'Journals', 'entries posting'], ['closing', 'Close the month', 'closing month-end'],
  ];
  const WORDS = [
    ['out', ['check out', 'checkout', 'check-out', 'out', 'leave']],
    ['in', ['check in', 'checkin', 'check-in', 'in', 'arrive']],
    ['pay', ['take payment', 'payment', 'pay', 'money']],
    ['clean', ['mark clean', 'clean']],
    ['book', ['new booking', 'walk-in', 'walk in', 'walkin', 'book', 'new']],
  ];
  const sameDay = (a, b) => String(a.number).localeCompare(String(b.number), undefined, { numeric: true });
  return {
    owes: {}, owesFor: 0, nextAt: 0, tileBusy: false,

    // ---- what can be done about a room ----
    // Who in the hotel owes money, by booking code. Only for people who may
    // see bills; a failed load leaves the amounts out rather than showing 0.
    async loadOwes() {
      if (!this.has('folio.post')) return;
      const got = {}, mine = ++this.owesFor;
      for (let page = 1; page <= 10; page++) {
        const r = await this.api('GET', '/bills?owing=1&size=100&page=' + page).catch(() => null);
        if (!r) { if (mine === this.owesFor) this.owes = {}; return; }
        for (const b of r.bills) got[b.ref] = b.balance_kobo;
        if (r.page * r.size >= r.total) break;
      }
      if (mine === this.owesFor) this.owes = got;
    },
    roomActs(r) {
      const out = [], desk = this.has('booking.manage'), c = r.current, a = r.arrival;
      const ready = ['clean', 'inspected'].includes(r.hk_status) && r.state !== 'out_of_order';
      const add = (ok, key, text, icon, go) => { if (ok) out.push({ key: key + r.id, text, icon, go }); };
      if (c) {
        const owe = this.owes[c.ref] || 0;
        const out_ = () => this.outOf(c.ref);
        const pay = () => this.go('booking', c.ref);
        add(desk && this.has('booking.view') && c.move_to, 'm', 'Move to room ' + c.move_to, 'bed', pay);
        if (r.state === 'due_out' && !owe) add(desk, 'o', 'Check out', 'checkout', out_);
        add(this.has('folio.post') && this.has('booking.view'), 'p', owe ? 'Take ' + naira(owe) : 'Take payment', 'cash', pay);
        if (r.state !== 'due_out' || owe) add(desk, 'o', 'Check out', 'checkout', out_);
        add(this.has('booking.view'), 'b', 'Open the bill', 'list', () => this.go('booking', c.ref));
      } else if (a) {
        add(desk, 'i', 'Check in', 'checkin', () => this.checkIn(a.ref));
        add(this.has('booking.view'), 'b', 'Open booking', 'list', () => this.go('booking', a.ref));
      } else if (ready && r.state === 'vacant') {
        add(desk, 'n', 'Book this room', 'plus', () => this.go('new', r.id + '|' + this.today));
      }
      add(this.has('housekeeping.work') && !r.dnd && ['dirty', 'cleaning'].includes(r.hk_status), 'c', 'Mark as clean', 'check', () => this.cleanNow(r));
      return out;
    },
    async doRoom(a) { this.tile = null; this.findClose(); await a.go(); },
    async cleanNow(r) {
      if (await this.run(() => this.api('POST', `/rooms/${r.id}/housekeeping`, { status: 'clean', note: r.hk_note || '' }), 'Room ' + r.number + ' is clean')) this.load();
    },
    // Check out from anywhere: the bill is read first, so nobody leaves with
    // money owed unnoticed.
    async outOf(ref) {
      const f = await this.run(() => this.api('GET', '/bookings/' + ref));
      if (!f) return;
      if (f.balance_kobo > 0) {
        if (await this.confirmAsk(f.booking.guest.name + ' still owes ' + naira(f.balance_kobo), { body: 'Room ' + f.booking.room_number + '. Take the payment first; checking out is on the same page.', yes: 'Open the bill' })) this.go('booking', ref);
        return;
      }
      if (await this.confirmAsk('Check out room ' + f.booking.room_number + '?', { body: f.booking.guest.name + ' has paid the whole bill' + (f.balance_kobo < 0 ? ' and is owed ' + naira(-f.balance_kobo) : '') + '.', yes: 'Check out' })) await this.checkOut(f);
    },

    // ---- the room board ----
    // 101 is on floor 1 and 1204 on floor 12. Hotels that number rooms any
    // other way get one list, as before.
    floorOf(r) { const m = /^(\d{1,2})\d\d$/.exec(String(r.number)); return m ? m[1] : ''; },
    hasFloors() { const f = new Set(this.board.map(r => this.floorOf(r))); return f.size > 1 && !f.has(''); },
    floorHead(list, i) { return this.hasFloors() && (i === 0 || this.floorOf(list[i]) !== this.floorOf(list[i - 1])) ? 'Floor ' + this.floorOf(list[i]) : ''; },
    // Refreshed while it is on the screen and nobody is in the middle of something.
    async boardTick() {
      if (this.view !== 'rooms' || document.hidden || this.tile || this.busy || this.ask) return;
      const b = await this.api('GET', '/board').catch(() => null);
      if (b && this.view === 'rooms' && !this.tile) { this.board = b; this.loadOwes(); }
    },

    // ---- Home: the one thing to do next ----
    // Most urgent first. A guest whose room isn't ready is not "check in".
    nextList() {
      const t = this.homeData.today; if (!t || !this.has('booking.manage') || !this.has('desk.today')) return [];
      const out = [], late = new Set(t.overstays), room = b => 'Room ' + b.room_number;
      const go = b => () => this.outOf(b.ref);
      for (const b of t.departures) if (late.has(b.ref)) out.push({ key: 'l' + b.ref, cls: 'bad', icon: 'clock', text: b.guest.name + ' is past check-out time', sub: room(b), btn: 'Check out', go: go(b) });
      for (const r of this.homeData.board || []) if (r.current && r.current.move_to)
        out.push({ key: 'v' + r.current.ref, cls: 'warn', icon: 'bed', text: r.current.guest + ' moves to room ' + r.current.move_to + ' today', sub: 'Now in room ' + r.number, btn: 'Open', go: () => this.go('booking', r.current.ref) });
      const wait = t.arrivals.filter(b => b.status === 'confirmed').map(b => ({ b, c: this.roomChip(b) }));
      const ready = w => !w.c || w.c.cls === 'good';
      for (const w of wait.filter(ready).sort((x, y) => !!y.b.arrived_at - !!x.b.arrived_at))
        out.push({ key: 'i' + w.b.ref, cls: 'good', icon: 'checkin', text: w.b.guest.name + (w.b.arrived_at ? ' is waiting' : ' arrives today'), sub: room(w.b) + ' is ready', btn: 'Check in', go: () => this.checkIn(w.b.ref) });
      for (const w of wait.filter(w => !ready(w)))
        out.push({ key: 'c' + w.b.ref, cls: 'warn', icon: 'broom', text: room(w.b) + ' is needed for ' + w.b.guest.name, sub: w.c.text, btn: 'See the room', go: () => this.go('rooms', w.b.room_number) });
      for (const b of t.departures) if (!late.has(b.ref)) out.push({ key: 'o' + b.ref, cls: 'info', icon: 'checkout', text: b.guest.name + ' leaves today', sub: room(b), btn: 'Check out', go: go(b) });
      return out;
    },
    nextUp() { const l = this.nextList(); return l.length ? { ...l[this.nextAt % l.length], at: this.nextAt % l.length + 1, of: l.length } : null; },

    // ---- one box for everything ----
    // "out 204" is { job: 'out', rest: '204' }; "ada" is no job at all.
    findJob(q) {
      const s = q.toLowerCase().replace(/\s+/g, ' ').trim();
      for (const [job, words] of WORDS) for (const w of words) if (s === w || s.startsWith(w + ' ')) return { job, rest: s.slice(w.length).trim() };
      return { job: '', rest: s };
    },
    findHits() {
      const q = this.find.q.trim(), { job, rest } = this.findJob(q), out = [];
      const board = this.homeData.board || this.board || [];
      const who = r => (r.current && r.current.guest) || (r.arrival && r.arrival.guest) || '';
      const act = { out: /^o/, in: /^i/, pay: /^p/, clean: /^c/, book: /^n/ };
      if (!q) { // nothing typed: this person's own jobs
        return this.jobs().slice(0, 6).map(j => ({ key: 'j' + j.title, icon: j.icon, text: j.title, sub: j.note, go: () => { location.hash = '#/' + j.href; } }));
      }
      const fits = r => !rest || String(r.number).toLowerCase().startsWith(rest) || who(r).toLowerCase().split(/\s+/).some(w => w.startsWith(rest)) || who(r).toLowerCase().startsWith(rest);
      if (job) {
        for (const r of board.filter(fits).sort(sameDay)) for (const a of this.roomActs(r)) if (act[job].test(a.key))
          out.push({ key: 'd' + a.key, icon: a.icon, text: a.text + ' · room ' + r.number, sub: who(r) || r.type_name, go: () => a.go() });
        if (job === 'book' && this.has('booking.manage')) out.unshift({ key: 'new', icon: 'plus', text: 'New booking', sub: 'Walk-in or a later date', go: () => this.go('new') });
        out.splice(7);
      } else if (rest.length && board.some(r => String(r.number).toLowerCase() === rest)) {
        const r = board.find(r => String(r.number).toLowerCase() === rest);
        for (const a of this.roomActs(r)) out.push({ key: 'd' + a.key, icon: a.icon, text: a.text + ' · room ' + r.number, sub: who(r) || r.type_name, go: () => a.go() });
      }
      const low = q.toLowerCase();
      if (low.length > 1) for (const s of this.navMenu()) for (const i of s.items) if (i.text.toLowerCase().split(/\s+/).some(w => w.startsWith(low)) || i.text.toLowerCase().startsWith(low))
        out.push({ key: 'm' + i.href, icon: i.icon, text: i.text, sub: 'Open this screen', go: () => { location.hash = '#/' + i.href; } });
      // The pages inside Accounts, by what people call them.
      if (low.length > 2 && this.has('report.view')) for (const [tab, text, words, may] of BOOKS)
        if ((!may || this.has(may)) && (text + ' ' + words).toLowerCase().split(/\s+/).some(w => w.startsWith(low)))
          out.push({ key: 'a' + tab, icon: 'list', text, sub: 'In Accounts', go: () => { location.hash = '#/accounts/' + tab; } });
      return out.concat(this.foundHits());
    },
    // Opening the box: today's rooms and debts, so jobs can be offered at once.
    async findOpen() {
      this.find.open = true; this.find.sel = -1;
      if (Date.now() - (this.find.at || 0) < 20000) return;
      this.find.at = Date.now();
      if (this.has('rooms.view')) { const b = await this.api('GET', '/board').catch(() => null); if (b) this.homeData.board = b; }
      this.loadOwes();
    },
    // "/" or Ctrl+K puts the cursor in the box, unless somebody is typing.
    findShortcut(e) {
      const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName) || e.target.isContentEditable;
      const wants = (e.key === '/' && !typing && !e.ctrlKey && !e.metaKey && !e.altKey) || ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k');
      if (!wants || !this.me || !this.canFind() || this.ask || this.tile || this.rr) return;
      e.preventDefault();
      if (window.innerWidth < 900) this.findPhone(); else document.getElementById('find-q').focus();
    },
  };
}
