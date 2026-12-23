// Accounts (#/accounts): trial balance, journal, account names and the
// QuickBooks export (T132). app.js fetches this file and accounts.css the first
// time Accounts is opened, and adds what is here to the app. The month or dates are the ones picked in Reports.
function accountsPage() {
  return {
    actab: 'summary', acBooks: null, acList: [], acAccount: '', acKind: '', acNames: null, acEdit: null,
    acAt: -1, acOpen: '',
    qb: null, qbList: [], qbFix: [], qbUndo: null,
    acKinds: { stay: 'Guest bill', payment: 'Payment', refund: 'Refund', sale: 'Bar & restaurant', expense: 'Expense', shift: 'Cash shift' },
    acTypes: { money: 'Cash and bank', asset: 'Current assets', liability: 'Current liabilities', income: 'Income', expense: 'Expenses' },

    async loadAccounts() {
      if (!this.rp.month) this.rp.month = this.today.slice(0, 7);
      if (!this.rp.from) { this.rp.from = this.rp.month + '-01'; this.rp.to = this.today; }
      const { from, to } = this.period(), q = `?from=${from}&to=${to}`;
      if (this.actab === 'names') { this.acNames = await this.run(() => this.api('GET', '/accounts/names')) || this.acNames; return; }
      if (this.actab === 'quickbooks') return this.loadQB();
      const b = await this.run(() => this.api('GET', '/accounts/summary' + q));
      if (b) { this.acBooks = b; this.acAt = -1; }
      if (this.actab === 'journal') await this.loadJournal();
    },
    async showAccounts(tab) { this.actab = tab; await this.loadAccounts(); },
    async loadJournal() {
      const { from, to } = this.period();
      await this.farList('journal', `/accounts/journal?from=${from}&to=${to}&account=${encodeURIComponent(this.acAccount)}&kind=${this.acKind}`,
        v => { this.acList = v; this.acOpen = ''; });
    },
    openAccount(name) { this.acAccount = name; this.acKind = ''; this.showAccounts('journal'); },
    acStep(n) {
      const d = new Date(this.rp.month + '-01T00:00:00Z'); d.setUTCMonth(d.getUTCMonth() + n);
      this.rp.month = d.toISOString().slice(0, 7); this.loadAccounts();
    },
    // ---- the statement's bars: a day each, or a month each for a long period ----
    acBars() {
      const long = this.acBooks.days.length > 62, by = new Map();
      for (const d of this.acBooks.days) {
        const key = long ? d.date.slice(0, 7) : d.date, x = by.get(key) || { key, earned: 0, spent: 0 };
        x.earned += d.income_kobo; x.spent += d.expenses_kobo; by.set(key, x);
      }
      const list = [...by.values()], up = Math.max(1, ...list.map(x => x.earned)), dn = Math.max(1, ...list.map(x => x.spent));
      return list.map(x => ({ ...x, up: 100 * Math.max(0, x.earned) / up, dn: 100 * Math.max(0, x.spent) / dn }));
    },
    // Both halves use one scale: the space each gets follows its tallest bar.
    acSplit() {
      const b = this.acBars(), up = Math.max(0, ...b.map(x => x.earned)), dn = Math.max(0, ...b.map(x => x.spent));
      return `--up:minmax(0,${up || 1}fr);--down:minmax(0,${dn || 0}fr)`;
    },
    acLabel(key) { return key.length === 7 ? this.monthLabel(key) : fmtDate(key); },
    acEnd(i) { const b = this.acBars().at(i); return b ? this.acLabel(b.key) : ''; },
    acRead() {
      const b = this.acBars()[this.acAt];
      return b ? this.acLabel(b.key) + ': earned ' + naira(b.earned) + ', spent ' + naira(b.spent) : 'Earned above the line, spent below it';
    },
    acMove(n) { this.acAt = Math.min(this.acBars().length - 1, Math.max(0, this.acAt < 0 && n < 0 ? 1e4 : this.acAt + n)); },
    // ---- the T-account: side 1 is debits, -1 credits ----
    acSide(side) {
      const list = this.acBooks.accounts.filter(t => t.net_kobo * side > 0);
      return Object.keys(this.acTypes).map(type => ({ type, list: list.filter(t => t.type === type) })).filter(g => g.list.length);
    },
    acTotal(side) { return this.acBooks.accounts.reduce((n, t) => n + Math.max(0, t.net_kobo * side), 0); },
    acOff() { return this.acBooks.checks.filter(c => !c.ok).length; },
    acValue(e) { return e.lines.reduce((n, l) => n + Math.max(0, l.kobo), 0); },
    acIcon(kind) {
      const name = { stay: 'bed', payment: 'cash', refund: 'cash', sale: 'glass', expense: 'receipt', shift: 'clock' }[kind];
      return `<svg class="i" aria-hidden="true"><use href="icons.svg#${name}"></use></svg>`;
    },
    // An amount with its kobo: accounts must agree exactly.
    exact(k) {
      const a = Math.abs(k || 0);
      return (k < 0 ? '−' : '') + '₦' + Math.floor(a / 100).toLocaleString('en-NG') + '.' + String(a % 100).padStart(2, '0');
    },
    async saveAccName() {
      const e = this.acEdit;
      const list = await this.run(() => this.api('POST', '/accounts/names', { key: e.key, name: e.name, code: e.code }), 'Account saved');
      if (list) { this.acNames = list; this.acEdit = null; }
    },

    // ---- QuickBooks ----
    async loadQB() {
      const list = await this.run(() => this.api('GET', '/accounts/exports'));
      if (!list) return;
      this.qbList = list;
      // Carry on from the day after the last export, up to yesterday.
      const sent = list.filter(x => !x.undone && !x.correction), last = sent.reduce((d, x) => x.to > d ? x.to : d, '');
      const newest = sent[0] || {}, yesterday = addDays(this.today, -1);
      let from = last || yesterday.slice(0, 8) + '01';
      if (from > yesterday) from = yesterday;
      this.qb = { from, to: yesterday, format: newest.format || 'online', detail: newest.detail || 'day', date_style: newest.date_style || 'dmy' };
      const fix = sent.length ? await this.api('GET', '/accounts/corrections').catch(() => null) || [] : [];
      this.qbFix = fix.flatMap(d => d.lines.map(l => ({ ...l, date: d.date, key: d.date + l.account })));
    },
    qbFormat() { this.qb.date_style = this.qb.format === 'desktop' ? 'mdy' : 'dmy'; },
    async makeQB(correction) {
      const q = this.qb;
      const x = await this.run(() => this.api('POST', '/accounts/exports', { from: q.from, to: addDays(q.to, 1), format: q.format, detail: q.detail,
        date_style: q.date_style, correction: !!correction }));
      if (!x) return;
      await this.fileQB(x);
      await this.loadQB();
    },
    async fileQB(x) {
      const res = await fetch(BASE + `/accounts/exports/${x.id}/file`, { headers: { Authorization: 'Bearer ' + this.token } }).catch(() => null);
      await this.saveFile(res, 'QuickBooks.zip');
    },
    async undoQB() {
      const u = this.qbUndo;
      const ok = await this.run(() => this.api('POST', `/accounts/exports/${u.id}/undo`, { reason: u.reason }), 'Export undone');
      if (ok) { this.qbUndo = null; await this.loadQB(); }
    },
    // The last three months, day by day: sent, changed since, or not sent.
    qbMonths() {
      const sent = this.qbList.filter(x => !x.undone && !x.correction), fixes = new Set(this.qbFix.map(l => l.date)), out = [];
      for (let i = 2; i >= 0; i--) {
        const d = new Date(this.today.slice(0, 7) + '-01T00:00:00Z'); d.setUTCMonth(d.getUTCMonth() - i);
        const month = d.toISOString().slice(0, 7), days = [];
        for (let day = month + '-01'; day.slice(0, 7) === month; day = addDays(day, 1)) {
          days.push({ date: day, state: day >= this.today ? 'later' : fixes.has(day) ? 'fix' : sent.some(x => x.from <= day && day < x.to) ? 'sent' : '' });
        }
        out.push({ month, days, sent: days.filter(x => x.state === 'sent' || x.state === 'fix').length, fixes: days.filter(x => x.state === 'fix').length });
      }
      return out;
    },
    qbSentText() {
      const last = this.qbList.filter(x => !x.undone && !x.correction).reduce((d, x) => x.to > d ? x.to : d, '');
      return last ? 'QuickBooks has everything you exported up to ' + fmtDate(addDays(last, -1)) + '.' : 'No day has been sent yet.';
    },
    qbDays(x) { return x.correction ? 'Correction' : fmtDate(x.from) + ' – ' + fmtDate(addDays(x.to, -1)); },
    async accountsCSV(name) {
      const { from, to } = this.period();
      const more = name === 'journal' ? `&account=${encodeURIComponent(this.acAccount)}&kind=${this.acKind}` : '';
      const res = await fetch(BASE + `/accounts/csv/${name}?from=${from}&to=${to}${more}`, { headers: { Authorization: 'Bearer ' + this.token } }).catch(() => null);
      await this.saveFile(res, name + '.csv');
    },
    async saveFile(res, name) {
      if (!res || !res.ok) {
        const d = res ? await res.json().catch(() => ({})) : {};
        this.toast(d.error || 'The download failed. Check the connection to the hotel server.', true);
        return;
      }
      const m = /filename="([^"]+)"/.exec(res.headers.get('Content-Disposition') || '');
      const a = document.createElement('a');
      a.href = URL.createObjectURL(await res.blob());
      a.download = m ? m[1] : name;
      document.body.appendChild(a); a.click(); a.remove();
      setTimeout(() => URL.revokeObjectURL(a.href), 2000);
    },
  };
}
