// Accounts (#/accounts): trial balance, journal, account names and the
// QuickBooks export (T133). app.js fetches this file and accounts.css the first
// time Accounts is opened, and adds what is here to the app. The month or dates are the ones picked in Reports.
function accountsPage() {
  return {
    actab: 'overview', acBooks: null, acS: null, acShow: 'profit', acBal: {}, acFind: '', acAll: false, acL: null, acLKey: '', acLRows: [], acLFind: '',
    // What is on the screen: jvOn a journal being written, jvSeen one being read.
    // The objects are never null, so a screen on its way out still finds them.
    jvOn: false, jvSeen: false, jv: { do: {}, f: {}, lines: [], memo: '', kind: '' }, jvOne: { lines: [], memo: '', number: '', status: '', date: '', created_at: '', posted_at: '' }, jvAsk: null, jvList: [], jvWaiting: 0, jvHintKobo: 0, acRules: null, cl: null, clNote: '', clOpen: null,
    acList: [], acAccount: '', acKind: '', acNames: null, acEdit: null,
    acAt: -1, acOpen: '',
    bkList: [], bkOn: false, bk: { rows: [], entries: [], status: '', from: '2026-01-01', to: '2026-02-01', name: '' }, bkAdding: false, bkNew: { read: null }, bkAll: false, bkPick: 0, bkFind: '', bkTick: [], bkUndo: null,
    qb: null, qbList: [], qbFix: [], qbUndo: null,
    acKinds: { stay: 'Guest bill', payment: 'Payment', refund: 'Refund', sale: 'Bar & restaurant', expense: 'Expense', shift: 'Cash shift', journal: 'Journal', held: 'Held back' },
    acTypes: { money: 'Cash and bank', asset: 'Owed to the hotel, stock, paid ahead', fixed: 'Property and equipment', liability: 'To pay within a year', loan: 'To pay later',
      equity: 'Owner’s money', income: 'Income', cost: 'Cost of sales', expense: 'Running costs', other_income: 'Other income', other_expense: 'Other costs' },
    acKindsOf: [['profit', 'Profit and loss'], ['balance', 'Balance sheet'], ['cash', 'Cash flow'], ['owner', 'Owner’s money'], ['trial', 'Trial balance']],
    acCsv: { profit: 'profit-and-loss', balance: 'balance-sheet', cash: 'cash-flow', owner: 'owners-money', trial: 'full-trial-balance' },
    acTabs() {
      const t = [['overview', 'Overview'], ['statements', 'Statements'], ['accounts', 'Accounts'], ['journal', 'Daily entries'], ['journals', 'Journals'], ...(this.has('ledger.write') ? [['bank', 'Bank']] : []), ['closing', 'Closing']];
      return this.has('data.export') ? [...t, ['quickbooks', 'QuickBooks']] : t;
    },

    acRequest: 0, acStatus: '', acReadAt: '',
    async loadAccounts() {
      const id = ++this.acRequest, tab = this.actab;
      const report = ['overview', 'statements', 'accounts', 'journal'].includes(tab);
      if (report && this.rp.custom && (!this.rp.from || !this.rp.to || this.rp.to < this.rp.from)) {
        this.acStatus = 'dates';
        return;
      }
      this.acStatus = report ? 'loading' : '';
      try {
        await this.acFetch(id, tab);
      } finally {
        if (report && id === this.acRequest && this.acStatus === 'loading') this.acStatus = 'error';
      }
    },
    async acFetch(id, tab) {
      const current = () => this.acRequest === id && this.actab === tab;
      if (!this.rp.month) this.rp.month = this.today.slice(0, 7);
      if (!this.rp.from) { this.rp.from = this.rp.month + '-01'; this.rp.to = this.today; }
      const { from, to } = this.period(), q = `?from=${from}&to=${to}`;
      if (this.actab === 'quickbooks') return this.loadQB();
      if (this.actab === 'closing') return this.loadClosing();
      if (!this.acNames || tab === 'accounts') {
        const names = await this.run(() => this.api('GET', '/accounts/names'));
        if (!current() || (!names && tab === 'accounts')) return;
        if (names) this.acNames = names;
      }
      if (!current()) return;
      if (tab === 'journals') return this.loadWritten();
      if (tab === 'bank') return this.loadBank();
      if (this.actab !== 'journal') {
        const s = await this.run(() => this.api('GET', '/accounts/statements' + q));
        if (!current() || !s) return;
        if (s.from !== from || s.to !== to || !s.upto) { this.acStatus = 'mismatch'; return; }
        if (tab === 'overview') {
          const books = await this.run(() => this.api('GET', '/accounts/summary' + q));
          if (!current() || !books) return;
          if (books.from !== from || books.to !== to || books.upto !== s.upto) {
            this.acStatus = 'mismatch';
            return;
          }
          this.acBooks = books;
          this.acAt = -1;
          this.acReadAt = new Date().toLocaleTimeString('en-NG', { hour: '2-digit', minute: '2-digit' });
        }
        this.acS = s;
        this.acBal = Object.fromEntries(s.trial.map(t => [t.key, t.closing_kobo]));
        if (tab === 'accounts' && this.acLKey) {
          const ledger = await this.loadLedger();
          if (!current() || !ledger) return;
        }
        this.acStatus = 'ready';
        return;
      }
      const b = await this.run(() => this.api('GET', '/accounts/summary' + q));
      if (!current() || !b) return;
      if (b.from !== from || b.to !== to) { this.acStatus = 'mismatch'; return; }
      const journal = await this.loadJournal();
      if (!current() || !journal) return;
      this.acBooks = b;
      this.acAt = -1;
      this.acStatus = 'ready';
    },
    async showAccounts(tab) { this.actab = tab; this.acL = null; this.acLKey = ''; this.acEdit = this.jvAsk = null; this.jvOn = this.jvSeen = false; await this.loadAccounts(); },
    async loadJournal() {
      const { from, to } = this.period();
      return this.farList('journal', `/accounts/journal?from=${from}&to=${to}&account=${encodeURIComponent(this.acAccount)}&kind=${this.acKind}`,
        v => { this.acList = v; this.acOpen = ''; });
    },
    openAccount(name) { const a = this.acNames.find(x => x.name === name); if (a) this.openLedger(a.key); },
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
      return b ? this.acLabel(b.key) + ': earned ' + this.acMoney(b.earned) + ', spent ' + this.acMoney(b.spent) : 'Earned above the line, spent below it';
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
      const name = { stay: 'bed', payment: 'cash', refund: 'cash', sale: 'glass', expense: 'receipt', shift: 'clock', journal: 'list', held: 'alert' }[kind];
      return `<svg class="i" aria-hidden="true"><use href="icons.svg#${name}"></use></svg>`;
    },
    // An amount with its kobo: accounts must agree exactly.
    acMoney(k, absolute = false) {
      return Number.isSafeInteger(k) ? this.exact(absolute ? Math.abs(k) : k) : 'Unavailable';
    },
    acResults() {
      const s = this.acS;
      return [
        ['Operating result', s.operating],
        ['Before tax', s.before_tax],
        [s.income_tax?.kobo < 0 ? 'Income tax credit' : 'Income tax', s.income_tax],
        ['Net result', s.net_profit],
      ].map(([name, total]) => ({ name, amount: this.acMoney(total?.kobo) }));
    },
    acFit(k) {
      const chars = this.acMoney(k, true).length;
      return { '--amount-size': Math.min(15, 155 / chars) + 'cqi' };
    },
    exact(k) {
      const a = Math.abs(k || 0);
      return (k < 0 ? '−' : '') + '₦' + Math.floor(a / 100).toLocaleString('en-NG') + '.' + String(a % 100).padStart(2, '0');
    },
    // Less than nothing is written the bookkeeper's way, in brackets.
    signed(k) { return k < 0 ? '(' + this.exact(-k) + ')' : this.exact(k); },
    side(k) { return k ? this.exact(Math.abs(k)) + (k > 0 ? ' Dr' : ' Cr') : '₦0.00'; },
    acName(key) { const a = (this.acNames || []).find(x => x.key === key); return a ? a.name : key; },

    // ---- what the hotel has, against who paid for it: two beams of one length ----
    acScales() {
      const s = this.acS, p = Object.fromEntries(s.balance.map(x => [x.key, x])), beam = (name, total, keys) => {
        const parts = keys.map(k => ({ key: k, name: p[k].name, kobo: p[k].kobo })).filter(x => x.kobo);
        const all = parts.reduce((n, x) => n + Math.max(0, x.kobo), 0);
        return { name, total, parts: parts.map(x => ({ ...x, share: all ? Math.max(0, x.kobo) / all : 0 })) };
      };
      return [beam('What it has', s.assets.kobo, ['money', 'asset', 'fixed']), beam('Who paid for it', s.liabilities.kobo + s.equity.kobo, ['equity', 'liability', 'loan'])];
    },

    // ---- statements as rows: head, line, sum, end (the double line) ----
    acTitle() { return this.acKindsOf.find(x => x[0] === this.acShow)[1]; },
    acStateText() {
      return { closed: 'These accounts are closed.', open: 'Not closed yet: these figures may still change.', running: 'So far: the period isn’t over.' }[this.acS.state];
    },
    acCols() {
      const s = this.acS, d = fmtDate, one = (a, b) => a.slice(8) === '01' && b.slice(8) === '01' && addDays(a, 32).slice(0, 7) === b.slice(0, 7) ? this.monthName(a) : d(a) + ' – ' + d(addDays(b, -1));
      return { profit: [one(s.from, s.to), one(s.before_from, s.before_to)], balance: [d(s.upto), d(addDays(s.from, -1))] }[this.acShow] || [one(s.from, s.to), ''];
    },
    acPaper() {
      const s = this.acS, out = [], line = (name, k, b, cls, key) => out.push({ name, kobo: k, before: b, cls: cls || '', key: key || '' });
      const part = (p, total) => {
        if (!p.lines.length) return;
        line(p.name, 0, 0, 'head');
        for (const l of p.lines) line(l.name, l.kobo, l.before_kobo, '', l.key);
        line(total, p.kobo, p.before_kobo, 'sum');
      };
      const sum = (name, x, cls) => line(name, x.kobo, x.before_kobo, cls || 'sum big');
      if (this.acShow === 'profit') {
        const [inc, cost, exp, oi, oe] = s.profit, tax = s.income_tax.kobo || s.income_tax.before_kobo;
        part(inc, 'Total income'); part(cost, 'Total cost of sales');
        if (cost.lines.length) sum('Gross profit', s.gross);
        part(exp, 'Total running costs');
        if (oi.lines.length || oe.lines.length) sum('Operating profit', s.operating);
        part(oi, 'Total other income'); part(oe, 'Total other costs');
        sum(s.before_tax.kobo < 0 ? 'Loss before tax' : 'Profit before tax', s.before_tax, tax ? 'sum big' : 'sum end');
        if (tax) { line('Company income tax', s.income_tax.kobo, s.income_tax.before_kobo, '', 'std:incometax'); sum('Profit after tax', s.net_profit, 'sum end'); }
      } else if (this.acShow === 'balance') {
        for (const p of s.balance.slice(0, 3)) part(p, 'Total');
        sum('Everything the hotel has', s.assets, 'sum end');
        for (const p of s.balance.slice(3)) part(p, 'Total');
        sum('Everything owed, and the owner’s money', { kobo: s.liabilities.kobo + s.equity.kobo, before_kobo: s.liabilities.before_kobo + s.equity.before_kobo }, 'sum end');
      } else if (this.acShow === 'cash') {
        line('In hand and at the bank at the start', s.cash_opening_kobo, 0, 'sum');
        for (const p of s.cash) part(p, 'Total');
        line('In hand and at the bank at the end', s.cash_closing_kobo, 0, 'sum end');
      } else if (this.acShow === 'owner') {
        s.owner.forEach((l, i) => line(l.name, l.kobo, 0, i === 0 ? 'sum' : i === s.owner.length - 1 ? 'sum end' : '', l.key));
      }
      return out;
    },
    acSum(field) { return this.acS.trial.reduce((n, t) => n + Math.max(0, t[field]), 0); },
    async statementsPDF() {
      const { from, to } = this.period();
      const res = await fetch(BASE + `/accounts/statements/pdf?from=${from}&to=${to}`, { headers: { Authorization: 'Bearer ' + this.token } }).catch(() => null);
      await this.saveFile(res, 'Financial statements.pdf');
    },

    // ---- the list of accounts, and one account's page ----
    acGroups() {
      const q = this.acFind.trim().toLowerCase();
      const list = this.acNames.filter(a => (this.acAll || a.key in this.acBal) && (!q || a.name.toLowerCase().includes(q) || a.code.startsWith(q)));
      return Object.keys(this.acTypes).map(type => ({ type, list: list.filter(a => a.type === type) })).filter(g => g.list.length);
    },
    openLedger(key) { this.jvSeen = false; this.actab = 'accounts'; this.acEdit = null; this.acLKey = key; this.acLFind = ''; this.loadAccounts(); window.scrollTo(0, 0); },
    async loadLedger() {
      const { from, to } = this.period(), key = this.acLKey;
      return this.farList('ledger', `/accounts/ledger?key=${encodeURIComponent(key)}&from=${from}&to=${to}&find=${encodeURIComponent(this.acLFind)}`, () => {}, 0, r => {
        if (key === this.acLKey) { this.acL = r; this.acLRows = r.rows.items; }
        return r.rows;
      });
    },
    // From any figure to what made it: the bill, the order's day, the shift.
    acSource(r) {
      if (r.kind === 'journal') return this.showAccounts('journals').then(() => this.jvOpen(r.journal_id));
      if (['stay', 'payment', 'refund'].includes(r.kind)) return this.go('booking', r.ref);
      if (r.kind === 'expense') return this.go('expenses');
      if (r.kind === 'shift') return this.go('shifts');
      if (r.kind === 'held') return this.showAccounts('closing');
      this.toast(r.ref + ', closed on ' + fmtDate(r.date));
    },
    editAcc(a) { this.acL = null; this.acLKey = ''; this.acEdit = { ...a, was: a.name, name: a.name === a.default ? '' : a.name }; window.scrollTo(0, 0); },
    async saveAcc() {
      const e = this.acEdit, full = this.has('ledger.accounts'), body = { key: e.key, name: e.name || '', code: e.code };
      const list = await this.run(() => full ? this.api('POST', '/accounts/chart', { ...body, type: e.type }) : this.api('POST', '/accounts/names', body), 'Account saved');
      if (list) { this.acNames = list; this.acEdit = null; if (!e.key) { this.acAll = true; this.acFind = e.name; } }
    },
    async switchAcc(a) {
      const list = await this.run(() => this.api('POST', '/accounts/chart', { key: a.key, name: a.name, code: a.code, active: !a.active }), a.active ? 'Account switched off' : 'Account switched on');
      if (list) { this.acNames = list; this.acL.account.active = !a.active; }
    },

    // ---- journals: what happened, in plain words, becomes debits and credits ----
    jvDoes: [
      { id: 'bank', kind: 'transfer', name: 'Moved money', hint: 'Cash taken to the bank, or to the safe', eg: 'Cash banked', fields: [{ id: 'from', name: 'From', from: 'money' }, { id: 'to', name: 'To', from: 'money' }, { id: 'amt', name: 'Amount' }],
        lines: (f, k) => [[f.to, k('amt')], [f.from, -k('amt')]] },
      { id: 'settle', kind: 'transfer', name: 'Card or online money reached the bank', hint: 'Paystack or the POS bank paid in, less charges', eg: 'Paystack payout', fields: [{ id: 'from', name: 'Paid in by', from: 'clearing' }, { id: 'to', name: 'Into', from: 'money' },
        { id: 'amt', name: 'What guests paid' }, { id: 'got', name: 'What reached the bank' }], lines: (f, k) => [[f.to, k('got')], ['exp:payment charges', k('amt') - k('got')], [f.from, -k('amt')]] },
      { id: 'buy', kind: 'general', name: 'Bought equipment', hint: 'Something that lasts for years, like a generator', eg: '60 kVA generator', fields: [{ id: 'what', name: 'What', from: 'fixed' }, { id: 'from', name: 'Paid from', from: 'pay' }, { id: 'amt', name: 'Cost' }],
        lines: (f, k) => [[f.what, k('amt')], [f.from, -k('amt')]] },
      { id: 'dep', kind: 'adjusting', name: 'Depreciation', hint: 'The part of its value equipment lost this month', eg: 'Depreciation for the month', fields: [{ id: 'what', name: 'For', from: 'dep' }, { id: 'amt', name: 'Amount' }],
        lines: (f, k) => [['exp:depreciation', k('amt')], [f.what, -k('amt')]] },
      { id: 'supplier', kind: 'general', name: 'Paid a supplier', hint: 'For a debt that is already in the books', eg: 'Paid for drinks', fields: [{ id: 'who', name: 'Which debt', from: 'owed' }, { id: 'from', name: 'Paid from', from: 'money' }, { id: 'amt', name: 'Amount' }],
        lines: (f, k) => [[f.who, k('amt')], [f.from, -k('amt')]] },
      { id: 'credit', kind: 'general', name: 'Bought on credit', hint: 'Goods or work received, to be paid later', eg: 'Drinks from the depot', fields: [{ id: 'what', name: 'What it was', from: 'spent' }, { id: 'who', name: 'Owed to', from: 'owed' }, { id: 'amt', name: 'Amount' }],
        lines: (f, k) => [[f.what, k('amt')], [f.who, -k('amt')]] },
      { id: 'owner', kind: 'general', name: 'Owner put money in', hint: 'Not a loan: the hotel keeps it', eg: 'Money from the owner', fields: [{ id: 'to', name: 'Into', from: 'money' }, { id: 'amt', name: 'Amount' }],
        lines: (f, k) => [[f.to, k('amt')], ['std:addcapital', -k('amt')]] },
      { id: 'draw', kind: 'general', name: 'Owner took money out', hint: 'For themselves, not for the hotel', eg: 'Owner’s drawings', fields: [{ id: 'from', name: 'From', from: 'money' }, { id: 'amt', name: 'Amount' }],
        lines: (f, k) => [['std:drawings', k('amt')], [f.from, -k('amt')]] },
      { id: 'loan', kind: 'general', name: 'Paid back a loan', hint: 'The loan and its interest, apart', eg: 'December repayment', fields: [{ id: 'who', name: 'Which loan', from: 'loan' }, { id: 'from', name: 'Paid from', from: 'money' }, { id: 'amt', name: 'Loan paid back' }, { id: 'int', name: 'Interest', free: true }],
        lines: (f, k) => [[f.who, k('amt')], ['std:interestout', k('int')], [f.from, -k('amt') - k('int')]] },
      { id: 'own', kind: 'general', name: 'Something else', hint: 'Write the debits and credits yourself', eg: '' },
    ],
    jvPick(from) {
      const a = this.acNames.filter(x => x.active), clearing = ['pos', 'paystack', 'other'], t = (...types) => a.filter(x => types.includes(x.type));
      return { money: t('money'), clearing: a.filter(x => clearing.includes(x.key)), fixed: t('fixed').filter(x => !x.key.startsWith('std:dep:')), dep: a.filter(x => x.key.startsWith('std:dep:')),
        pay: [...t('money'), ...t('liability', 'loan')], owed: t('liability'), spent: t('asset', 'cost', 'expense').filter(x => x.key !== 'guests' && !clearing.includes(x.key)), loan: [...t('loan'), ...a.filter(x => x.key === 'std:shortloan')] }[from] || [];
    },
    jvAccounts() {
      const a = this.acNames.filter(x => x.active && (this.jv.kind !== 'opening' || !['income', 'cost', 'expense', 'other_income', 'other_expense'].includes(x.type)));
      return Object.keys(this.acTypes).map(type => ({ type, list: a.filter(x => x.type === type) })).filter(g => g.list.length);
    },
    jvLine(l) { this.jv.lines.push({ id: Math.random(), key: '', debit: '', credit: '', problem: '', text: '', ...l }); },
    jvStart(k) {
      this.jv = { id: 0, do: k, kind: k.kind, date: this.today, memo: '', f: {}, lines: [] };
      if (!k.fields) { this.jvLine(); this.jvLine(); }
      this.jvOn = true; this.jvSeen = false;
      window.scrollTo(0, 0);
    },
    async jvOpening() {
      await this.showAccounts('journals');
      this.jvStart({ id: 'opening', kind: 'opening', name: 'Opening balances', hint: 'What the hotel had and owed when these books began', eg: 'From our old books' });
      this.jv.date = this.today.slice(0, 7) + '-01'; this.jv.memo = 'Opening balances';
      this.jv.lines = [];
      for (const key of ['transfer', 'cash', 'guests', 'std:suppliers', 'std:capital', 'std:retained']) this.jvLine({ key });
      this.jvHint();
    },
    async jvHint() {
      this.jvHintKobo = 0;
      const x = await this.api('GET', '/accounts/opening/hint?date=' + this.jv.date).catch(() => null);
      if (x) this.jvHintKobo = x.guests_kobo;
    },
    async jvFile(ev) {
      const file = ev.target.files[0]; ev.target.value = '';
      if (!file) return;
      if (file.size > 60000) { this.toast('That file is too large. Send the trial balance, not the whole ledger.', true); return; }
      const text = await file.text(), r = await this.run(() => this.api('POST', '/accounts/opening/read', { text }));
      if (!r) return;
      const plain = k => (k / 100).toFixed(2);
      this.jv.lines = [];
      for (const x of r.rows) this.jvLine({ key: x.key, text: x.key ? '' : x.text, problem: x.problem, debit: x.kobo > 0 ? plain(x.kobo) : '', credit: x.kobo < 0 ? plain(-x.kobo) : '' });
      this.toast(r.rows.length + ' balances read' + (r.problems ? ', ' + r.problems + ' to look at' : ''), r.problems > 0);
    },
    jvLines() {
      const j = this.jv;
      if (j.do.fields) return j.do.lines(j.f, id => toKobo(j.f[id])).filter(l => l[1]).map(l => ({ key: l[0], kobo: l[1] }));
      return j.lines.filter(l => l.key || l.debit || l.credit).map(l => ({ key: l.key, kobo: toKobo(l.debit) - toKobo(l.credit) })).filter(l => l.kobo || j.kind !== 'opening');
    },
    jvDiff() { return this.jvLines().reduce((n, l) => n + l.kobo, 0); },
    jvDiffText() {
      const d = this.jvDiff(), debit = this.jvLines().reduce((n, l) => n + Math.max(0, l.kobo), 0);
      if (!debit && !d) return 'Debits and credits must come to the same.';
      return d ? 'Out by ' + this.exact(Math.abs(d)) + ': ' + (d > 0 ? 'debits' : 'credits') + ' are more.' : 'It balances: ' + this.exact(debit) + ' on each side.';
    },
    jvReady() { const l = this.jvLines(); return l.length > 1 && !this.jvDiff() && l.every(x => x.key && x.kobo) && !!this.jv.memo.trim() && !(this.jv.do.id === 'bank' && this.jv.f.from === this.jv.f.to); },
    jvMayPost(j) { return this.has('ledger.post') && !(this.acRules && this.acRules.two_people && (!j || j.created_by === this.me.id)); },
    async jvSave(send) {
      const j = this.jv, post = send && this.jvMayPost();
      const saved = await this.run(() => this.api('POST', '/accounts/written', { id: j.id, date: j.date, kind: j.kind, memo: j.memo, send, lines: this.jvLines() }));
      if (!saved) return;
      j.id = saved.id; j.number = saved.number; // pressed again after a refusal, it changes the same journal
      if (post && !await this.run(() => this.api('POST', `/accounts/written/${saved.id}/post`, {}))) return;
      this.toast(post ? saved.number + ' is in the books' : send ? saved.number + ' sent for approval' : saved.number + ' saved as a draft');
      this.jvOn = false; await this.loadWritten();
    },
    async loadWritten() {
      if (!this.acRules) this.acRules = await this.api('GET', '/accounts/rules').catch(() => null);
      await this.farList('written', '/accounts/written?status=', v => { this.jvList = v; });
      const w = await this.api('GET', '/accounts/written?status=waiting&page=1&size=1').catch(() => null);
      this.jvWaiting = w ? w.total : 0;
    },
    async jvOpen(id) { const j = await this.run(() => this.api('GET', '/accounts/written/' + id)); if (j) { this.jvOne = j; this.jvSeen = true; this.jvAsk = null; window.scrollTo(0, 0); } },
    jvEdit(j) {
      this.jvStart({ id: 'own', kind: j.kind, name: j.memo, hint: 'Write the debits and credits yourself' });
      Object.assign(this.jv, { id: j.id, number: j.number, date: j.date, memo: j.memo, kind: j.kind, lines: [] });
      for (const l of j.lines) this.jvLine({ key: l.key, debit: l.kobo > 0 ? (l.kobo / 100).toFixed(2) : '', credit: l.kobo < 0 ? (-l.kobo / 100).toFixed(2) : '' });
    },
    async jvDo(what, body) {
      const done = { post: 'Approved: it is in the books', back: 'Sent back', discard: 'Discarded', reverse: 'Reversed' }[what];
      const j = await this.run(() => this.api('POST', `/accounts/written/${this.jvOne.id}/${what}`, body || {}), done);
      if (j) { this.jvAsk = null; if (what === 'discard') { this.jvSeen = false; } else await this.jvOpen(j.id); await this.loadWritten(); }
    },
    jvState(j) { return j.reversed_by ? 'Reversed' : j.reversal_of ? 'Reversal' : { draft: 'Draft', waiting: 'To approve', posted: 'In the books', discarded: 'Discarded' }[j.status]; },
    jvChip(j) { return j.reversed_by || j.status === 'discarded' ? '' : { draft: '', waiting: 'hold', posted: 'clean' }[j.status]; },

    // ---- closing months ----
    async loadClosing() {
      const [c, r] = await Promise.all([this.run(() => this.api('GET', '/accounts/closing')), this.api('GET', '/accounts/rules').catch(() => null)]);
      if (c) this.cl = c;
      if (r) this.acRules = r;
    },
    clName(c) {
      const last = addDays(c.to, -1);
      return c.from.slice(8) === '01' && c.from.slice(0, 7) === last.slice(0, 7) ? this.monthName(c.from) : fmtDate(c.from) + ' – ' + fmtDate(last);
    },
    clLast() { const c = this.cl.closes.find(x => !x.reopened); return c ? c.id : 0; },
    clGo(where) { if (where === 'opening') return this.jvOpening(); if (where === 'written') return this.showAccounts('journals'); this.go(where); },
    async closeMonth() {
      const c = this.cl, name = this.clName(c);
      if (await this.run(() => this.api('POST', '/accounts/closing', { from: c.from, to: c.to, note: this.clNote }), name + ' is closed')) { this.clNote = ''; await this.loadClosing(); }
    },
    async reopenMonth() {
      const o = this.clOpen;
      if (await this.run(() => this.api('POST', `/accounts/closing/${o.id}/reopen`, { reason: o.reason }), o.name + ' is open again')) { this.clOpen = null; await this.loadClosing(); }
    },
    async bringLate() { if (await this.run(() => this.api('POST', '/accounts/closing/late', {}), 'Brought into this month')) await this.loadClosing(); },
    async saveRules() { const r = await this.run(() => this.api('POST', '/accounts/rules', this.acRules), 'Rules saved'); if (r) this.acRules = r; },

    // ---- bank statements ----
    async loadBank() {
      const list = await this.run(() => this.api('GET', '/accounts/bank'));
      if (list) this.bkList = list;
      if (this.bkOn) await this.bkOpen(this.bk.id);
    },
    bkName(s) { return this.clName(s); },
    bkStates: { open: 'Not finished', agreed: 'Agreed', undone: 'Undone' },
    bkAccounts() { return (this.acNames || []).filter(a => a.type === 'money' && a.key !== 'cash' && a.active); },
    async bkOpen(id) {
      const c = await this.run(() => this.api('GET', '/accounts/bank/' + id));
      if (c) this.bkShow(c);
    },
    bkShow(c) { this.bk = c; this.bkOn = true; this.bkPick = 0; this.bkTick = []; this.bkFind = ''; this.bkUndo = null; },
    bkStart() {
      const key = (this.bkList.find(s => s.status !== 'undone') || { account: 'transfer' }).account;
      this.bkNew = { account: key, name: '', text: '', from: '', upto: '', opening: '', closing: '', read: null };
      this.bkAdding = true;
      this.bkFollow();
    },
    // The next statement starts where the last one of the account ended.
    bkFollow() {
      const n = this.bkNew, last = this.bkList.find(s => s.account === n.account && s.status !== 'undone');
      n.last = last || null;
      if (last) { n.from = last.to; n.opening = (last.closing_kobo / 100).toFixed(2); }
    },
    async bkFile(ev) {
      const file = ev.target.files[0], n = this.bkNew;
      n.read = null; n.text = ''; n.name = '';
      if (!file) return;
      if (file.size > 2 * 1024 * 1024) { this.toast('That file is too large. Ask the bank for one month at a time', true); ev.target.value = ''; return; }
      const text = await file.text(), read = await this.run(() => this.api('POST', '/accounts/bank/read', { text }));
      if (!read || this.bkNew !== n) { ev.target.value = ''; return; }
      n.read = read; n.text = text; n.name = file.name;
      if (!n.last) n.from = read.from ? read.from.slice(0, 7) + '-01' : '';
      if (read.upto) {
        const next = new Date(read.upto.slice(0, 7) + '-01T00:00:00Z'); next.setUTCMonth(next.getUTCMonth() + 1);
        const end = addDays(next.toISOString().slice(0, 10), -1);
        n.upto = end > this.today ? read.upto : end;
      }
      if (read.balances) { if (!n.last) n.opening = (read.opening_kobo / 100).toFixed(2); n.closing = (read.closing_kobo / 100).toFixed(2); }
    },
    async bkSave() {
      const n = this.bkNew;
      const c = await this.run(() => this.api('POST', '/accounts/bank', { account: n.account, from: n.from, to: addDays(n.upto, 1), opening_kobo: toKobo(n.opening), closing_kobo: toKobo(n.closing), file_name: n.name, text: n.text }));
      if (c) { this.bkAdding = false; this.bkShow(c); this.bkAll = false; window.scrollTo(0, 0); }
    },
    bkRows() { return this.bk.rows.filter(r => this.bkAll || this.bk.status !== 'open' || r.left_kobo || r.matches.some(m => m.gone)); },
    bkSure() { return this.bk.rows.filter(r => r.sure && r.offer); },
    bkEntry(source) { return this.bk.entries.find(e => e.source === source) || { memo: '', date: this.today }; },
    async bkSend(what, body, done) {
      const c = await this.run(() => this.api('POST', `/accounts/bank/${this.bk.id}/${what}`, body), done);
      if (c) this.bkShow(c);
      return c;
    },
    bkMatch(rows) { return this.bkSend('match', { pairs: rows.map(r => ({ line: r.id, source: r.offer })) }, rows.length > 1 ? rows.length + ' lines matched' : 'Matched'); },
    bkMatchTicked(r) { return this.bkSend('match', { pairs: this.bkTick.map(source => ({ line: r.id, source })) }, 'Matched'); },
    // What could be this line: money the same way, the nearest amount first.
    bkCould(r) {
      const find = this.bkFind.trim().toLowerCase(), far = e => Math.abs(e.left_kobo - r.left_kobo);
      return this.bk.entries.filter(e => e.left_kobo > 0 === r.left_kobo > 0 && (!find || (e.memo + ' ' + e.ref).toLowerCase().includes(find)))
        .sort((a, b) => far(a) - far(b) || Math.abs(new Date(a.date) - new Date(r.date)) - Math.abs(new Date(b.date) - new Date(r.date))).slice(0, 30);
    },
    bkTicked() { return this.bkTick.reduce((n, s) => n + this.bkEntry(s).left_kobo, 0); },
    // A line the books don't have: a journal, written and approved as always.
    async bkWrite(r) {
      const key = this.bk.account, out = r.left_kobo < 0, v = (Math.abs(r.left_kobo) / 100).toFixed(2);
      await this.showAccounts('journals');
      this.jvStart(out ? { id: 'own', kind: 'general', name: 'Money the bank took', hint: 'Choose what it was for, such as Bank Charges', eg: 'Bank charges for December' }
        : { id: 'own', kind: 'general', name: 'Money the bank received', hint: 'Choose where it came from, such as card payments waiting for the bank', eg: 'Card payments paid in' });
      this.jv.date = r.date; this.jv.lines = [];
      this.jvLine({ key: out ? '' : key, debit: v });
      this.jvLine({ key: out ? key : '', credit: v });
    },
    async bkAgree() { if (await this.bkSend('agree', {}, 'The bank and the books agree')) await this.loadBank(); },
    async bkUndoNow() {
      const s = await this.run(() => this.api('POST', `/accounts/bank/${this.bk.id}/undo`, { reason: this.bkUndo.reason }), 'Statement undone');
      if (s) { this.bkOn = false; this.bkUndo = null; await this.loadBank(); }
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
      const more = name === 'ledger' ? `&key=${encodeURIComponent(this.acLKey)}&find=${encodeURIComponent(this.acLFind)}` : name === 'journal' ? `&account=${encodeURIComponent(this.acAccount)}&kind=${this.acKind}` : '';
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

// Bank check stays in this browser. Only accept the documented, unquoted
// NGN template. No CSV data goes into the app's request or retry caches.
function bankKobo(value, label) {
  const s = value.trim();
  if (!/^-?\d{1,17}(?:\.\d{1,2})?$/.test(s)) throw Error(label + ': use 1250.00 or -1250.00, without commas.');
  const [whole, fraction = ''] = s.replace(/^-/, '').split('.');
  const k = (BigInt(whole) * 100n + BigInt(fraction.padEnd(2, '0'))) * (s.startsWith('-') ? -1n : 1n);
  return bankLimit(k, label);
}

function bankLimit(k, label) {
  if (k < -9223372036854775807n || k > 9223372036854775807n) throw Error(label + ': amount too large.');
  return k;
}

function bankAmount(k) {
  const a = k < 0n ? -k : k;
  return (k < 0n ? '−' : '') + '₦' + (a / 100n).toLocaleString('en-NG') + '.' + String(a % 100n).padStart(2, '0');
}

async function checkBankCSV(file, ledger, start, end, progress, cancelled) {
  if (!file || !file.size || file.size > 12 * 1024 * 1024) throw Error('Choose a non-empty CSV up to 12 MB.');
  if (![ledger.opening_kobo, ledger.closing_kobo].every(Number.isSafeInteger)) throw Error('Ledger totals exceed browser precision.');
  const opening = bankKobo(start, 'Opening balance'), closing = bankKobo(end, 'Closing balance');
  const seen = new Set(), began = performance.now(), decoder = new TextDecoder('utf-8', { fatal: true });
  let count = 0, repeats = 0, incoming = 0n, outgoing = 0n, balance = opening, pending = '', row = 0, split = false;
  function read(line) {
    row++;
    const label = 'Row ' + row;
    if (line.length > 256 || /[\x00-\x1f"\x7f]/.test(line)) throw Error(label + ': use short, unquoted fields.');
    const cells = line.split(',').map(x => x.trim());
    if (row === 1) {
      const header = cells.join(',').toLowerCase();
      split = header === 'date,reference,debit,credit';
      if (!split && header !== 'date,reference,amount') throw Error('Check the column names and order shown above.');
      return;
    }
    if (++count > 100000) throw Error('Choose a shorter period, up to 100,000 rows.');
    if (cells.length !== (split ? 4 : 3)) throw Error(label + ': check the number of columns.');
    const [day, ref, amount, credit] = cells;
    const d = new Date(day + 'T00:00:00Z');
    if (!/^\d{4}-\d\d-\d\d$/.test(day) || !Number.isFinite(+d) || d.toISOString().slice(0, 10) !== day ||
        day < ledger.from || day >= ledger.to) throw Error(label + ': use a valid YYYY-MM-DD date in this period.');
    if (ref && !/^[A-Za-z0-9][A-Za-z0-9 ._/-]{0,63}$/.test(ref)) throw Error(label + ': use a short transaction reference or leave it blank.');
    let k = bankKobo(amount || '0', label);
    if (split) {
      const c = bankKobo(credit || '0', label);
      if (c < 0n || k < 0n || (k && c)) throw Error(label + ': enter one positive debit or credit.');
      k = c - k;
    }
    if (!k) throw Error(label + ': missing or zero movement.');
    balance = bankLimit(balance + k, label);
    if (k > 0n) incoming = bankLimit(incoming + k, label);
    else outgoing = bankLimit(outgoing - k, label);
    const key = day + ':' + k + ':' + ref.toUpperCase();
    if (seen.has(key)) repeats++;
    else seen.add(key);
  }
  const chunk = 32768;
  for (let i = 0; i < file.size; i += chunk) {
    if (cancelled()) throw Error('Check stopped.');
    if (performance.now() - began > 30000) throw Error('Check timed out. Try a shorter period.');
    let text;
    try { text = decoder.decode(await file.slice(i, i + chunk).arrayBuffer(), { stream: i + chunk < file.size }); }
    catch { throw Error('Could not read the file. Save as UTF-8 CSV.'); }
    const lines = (pending + text).split('\n');
    pending = lines.pop();
    for (const line of lines) read(line.replace(/\r$/, ''));
    if (pending.length > 257) throw Error('Row ' + (row + 1) + ': line too long.');
    progress(Math.min(100, Math.floor(100 * (i + chunk) / file.size)));
  }
  if (pending) read(pending.replace(/\r$/, ''));
  if (!count) throw Error('The file needs at least one movement.');
  if (balance !== closing) throw Error('The file ends at ' + bankAmount(balance) + '. Check the rows and closing balance.');
  const before = opening - BigInt(ledger.opening_kobo), after = closing - BigInt(ledger.closing_kobo);
  return { count, repeats, incoming: bankAmount(incoming), outgoing: bankAmount(outgoing),
    before: bankAmount(before), after: bankAmount(after), agrees: !before && !after };
}

function bankCheck() {
  let generation = 0;
  return {
    start: '', end: '', result: null, problem: '', busy: false, percent: 0,
    resetCheck() { generation++; this.busy = false; this.result = null; this.problem = ''; },
    destroy() { generation++; },
    async compare(file, ledger) {
      this.resetCheck();
      const current = generation;
      this.busy = true;
      this.percent = 0;
      try {
        const result = await checkBankCSV(file, ledger, this.start, this.end,
          n => { if (current === generation) this.percent = n; }, () => current !== generation);
        if (current === generation) this.result = result;
      } catch (error) {
        if (current === generation) this.problem = error.message;
      } finally {
        if (current === generation) this.busy = false;
      }
    },
  };
}
