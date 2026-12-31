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
    acKinds: { stay: 'Guest bill', payment: 'Payment', refund: 'Refund', sale: 'Bar & restaurant', expense: 'Expense', company: 'Company account', supplier: 'Supplier account', shift: 'Cash shift', journal: 'Journal', held: 'Held back' },
    acTypes: { money: 'Cash and bank', asset: 'Owed to the hotel, stock, paid ahead', fixed: 'Property and equipment', liability: 'To pay within a year', loan: 'To pay later',
      equity: 'Owner’s money', income: 'Income', cost: 'Cost of sales', expense: 'Running costs', other_income: 'Other income', other_expense: 'Other costs' },
    acKindsOf: [['profit', 'Profit and loss'], ['balance', 'Balance sheet'], ['cash', 'Cash flow'], ['owner', 'Owner’s money'], ['trial', 'Trial balance']],
    acCsv: { profit: 'profit-and-loss', balance: 'balance-sheet', cash: 'cash-flow', owner: 'owners-money', trial: 'full-trial-balance' },
    acTabs() {
      const t = [['overview', 'Overview'], ['statements', 'Statements'], ['accounts', 'All accounts'], ['journal', 'Daily entries'], ['journals', 'Journals'], ...(this.has('ledger.write') ? [['companies', 'Companies'], ['suppliers', 'Suppliers'], ['bank', 'Bank']] : []), ['departments', 'Departments'], ['stock', 'Stock value'], ...(this.has('payroll.manage') ? [['salaries', 'Salaries']] : []), ['equipment', 'Equipment'], ['budget', 'Budget'], ['closing', 'Closing']];
      return this.has('data.export') ? [...t, ['quickbooks', 'QuickBooks']] : t;
    },

    // The pages in six groups, so nobody reads fifteen names to find one.
    acAreasOf: [['overview', 'Overview', '', ['overview']], ['results', 'Results', '', ['statements', 'departments', 'budget']], ['owing', 'Owing', '', ['companies', 'suppliers']],
      ['money', 'Bank and pay', '', ['bank', 'salaries']], ['store', 'Stock and equipment', 'Stock', ['stock', 'equipment']], ['books', 'The books', 'Books', ['accounts', 'journal', 'journals', 'closing', 'quickbooks']]],
    acAreas() {
      const may = this.acTabs();
      return this.acAreasOf.map(([key, name, brief, tabs]) => ({ key, name, brief: brief || name, tabs: may.filter(t => tabs.includes(t[0])) })).filter(g => g.tabs.length);
    },
    acArea() { return this.acAreas().find(g => g.tabs.some(t => t[0] === this.actab)) || this.acAreas()[0]; },
    acLast: {}, // the page last open in each group
    openGroup(g) { if (g.key !== this.acArea().key) this.showAccounts(g.tabs.some(t => t[0] === this.acLast[g.key]) ? this.acLast[g.key] : g.tabs[0][0]); },

    // ---- what waits for this person ----
    acTodo: null,
    async loadTodo() { const v = await this.api('GET', '/accounts/todo').catch(() => null); if (v) this.acTodo = v; },
    acPageOf(t) { return { orders: 'suppliers', unbilled: 'suppliers', deliveries: 'stock', counts: 'stock', sorting: 'stock' }[t] || t; },
    acWaits(tabs) { return (this.acTodo || []).filter(t => t.key === 'approve' && tabs.some(x => x[0] === this.acPageOf(t.tab))).reduce((n, t) => n + t.n, 0); },
    acTodoText(t) {
      const many = (one, more) => t.n + ' ' + (t.n === 1 ? one : more);
      switch (t.key) {
        case 'approve': return many(...{ journals: ['journal', 'journals'], companies: ['company record', 'company records'], suppliers: ['supplier record', 'supplier records'], orders: ['order', 'orders'], budget: ['budget', 'budgets'],
          departments: ['rule for sharing costs', 'rules for sharing costs'], counts: ['stock count', 'stock counts'], sorting: ['change to how stock is sorted', 'changes to how stock is sorted'] }[t.tab]) + ' to approve';
        case 'late': return (t.n === 1 ? t.name + ' is' : t.n + ' companies are') + ' late with ' + this.exact(t.kobo);
        case 'pay': return (t.n === 1 ? t.name + ' is' : t.n + ' suppliers are') + ' to be paid ' + this.exact(t.kobo) + ' by ' + fmtDate(addDays(this.today, 3));
        case 'unbilled': return 'Goods worth ' + this.exact(t.kobo) + ' came without a bill';
        case 'cost': return many('delivery has', 'deliveries have') + ' no cost yet';
        case 'bank': return many('bank statement isn’t', 'bank statements aren’t') + ' finished';
        case 'salaries': return 'The salaries of ' + this.monthLabel(t.name) + ' aren’t written yet';
        case 'close': return t.n === 1 ? this.monthLabel(t.name) + ' can be closed' : t.n + ' months can be closed, first ' + this.monthLabel(t.name);
      }
      return '';
    },
    acTodoBtn: { approve: 'Look', late: 'See who', pay: 'See the bills', unbilled: 'See the orders', cost: 'Type the costs', bank: 'Carry on', salaries: 'Write them', close: 'Check it' },
    async acTodoGo(t) {
      await this.showAccounts(this.acPageOf(t.tab));
      if (t.key === 'late' || t.key === 'pay') return this.ptShow('ages');
      if (t.tab === 'orders' || t.tab === 'unbilled') return this.ptShow(t.tab);
      if (['deliveries', 'counts', 'sorting'].includes(t.tab)) return this.svShow(t.tab);
    },
    // Nothing of this page has come yet.
    acBlank() { return { departments: !this.dp, stock: !this.sv && this.svView === 'value', salaries: !this.pay, equipment: !this.eqL, budget: !this.bg, closing: !this.cl, quickbooks: !this.qb }[this.actab]; },

    // Each page has its own address, so Back goes back and a page can be kept
    // as a bookmark.
    acGo(tab) {
      this.actab = this.param = tab; this.acLast[this.acArea().key] = tab;
      if (this.view === 'accounts' && location.hash !== '#/accounts/' + tab) history.pushState(null, '', '#/accounts/' + tab);
      this.$nextTick(() => document.querySelectorAll('.ac-tabs,.ac-sub').forEach(n => { const on = n.querySelector('[aria-current=true]'); if (on) n.scrollLeft = on.offsetLeft - n.offsetLeft - (n.clientWidth - on.offsetWidth) / 2; }));
    },

    acRequest: 0, acStatus: '', acReadAt: '', acWait: false,
    async loadAccounts() {
      const want = this.param || 'overview';
      if (this.view === 'accounts' && want !== this.actab) { // Back, Forward, or an address typed
        const ok = this.acTabs().some(t => t[0] === want);
        if (!ok) history.replaceState(null, '', '#/accounts');
        this.acReset(); this.acGo(ok ? want : 'overview');
      }
      const id = ++this.acRequest, tab = this.actab;
      this.loadTodo();
      const report = ['overview', 'statements', 'accounts', 'journal'].includes(tab);
      if (report && this.rp.custom && (!this.rp.from || !this.rp.to || this.rp.to < this.rp.from)) {
        this.acStatus = 'dates';
        return;
      }
      this.acStatus = report ? 'loading' : ''; this.acWait = !report;
      try {
        await this.acFetch(id, tab);
      } finally {
        if (report && id === this.acRequest && this.acStatus === 'loading') this.acStatus = 'error';
        if (id === this.acRequest) this.acWait = false;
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
      if (tab === 'equipment') return this.loadEquipment();
      if (tab === 'budget') return this.loadBudget();
      if (tab === 'departments') return this.loadDepartments();
      if (tab === 'stock') return this.loadStockValue();
      if (tab === 'salaries') return this.loadSalaries();
      if (tab === 'companies' || tab === 'suppliers') return this.loadParties();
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
          this.acReadAt = new Date().toLocaleTimeString('en-GB', { hour: 'numeric', minute: '2-digit', hour12: true });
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
    async showAccounts(tab) { this.acReset(); this.acGo(tab); await this.loadAccounts(); },
    acReset() { this.ptOn = false; this.ptEditOn = this.ptFormOn = this.ptAskOn = this.poOn = this.poSeen = this.eqOn = this.eqGoneOn = this.bgOn = this.dpOn = this.svOn = false; this.svView = 'value'; this.svCostOn = 0; this.dpAt = ''; this.ptFind = ''; this.ptView = 'list'; this.acL = null; this.acLKey = ''; this.acEdit = this.jvAsk = null; this.jvOn = this.jvSeen = false; },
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
      const name = { stay: 'bed', payment: 'cash', refund: 'cash', sale: 'glass', expense: 'receipt', company: 'receipt', supplier: 'receipt', shift: 'clock', journal: 'list', held: 'alert' }[kind];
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
    openLedger(key) { this.jvSeen = false; this.acGo('accounts'); this.acEdit = null; this.acLKey = key; this.acLFind = ''; this.loadAccounts(); window.scrollTo(0, 0); },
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
      if (r.kind === 'company' || r.kind === 'supplier') return this.showAccounts(r.kind === 'company' ? 'companies' : 'suppliers');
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
      if (!c.to) return ''; // no month is over yet
      const last = addDays(c.to, -1);
      return c.from.slice(8) === '01' && c.from.slice(0, 7) === last.slice(0, 7) ? this.monthName(c.from) : fmtDate(c.from) + ' – ' + fmtDate(last);
    },
    clLast() { const c = this.cl.closes.find(x => !x.reopened); return c ? c.id : 0; },
    clGo(where) { if (where === 'opening') return this.jvOpening(); if (where === 'written') return this.showAccounts('journals'); if (where === 'suppliers') return this.showAccounts('suppliers'); this.go(where); },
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

    // ---- companies that pay later, suppliers who are paid later ----
    ptOn: false, ptList: [], ptWait: [], ptFind: '', ptView: 'list', pt: { open: [], unused: [], settle: [] }, ptDocs: [], 
    ptEditOn: false, ptFormOn: false, ptAskOn: false, ptEdit: {}, ptForm: { kind: 'receipt', settle: {} }, ptAsk: {}, ptAges: null, ptDay: '', ptFrom: '', ptTo: '', ptTry: null,
    ptLate: [['not_due', 'Not due yet'], ['days_30', '1–30 days late'], ['days_60', '31–60 days'], ['days_90', '61–90 days'], ['older', 'Over 90 days'], ['disputed', 'Disputed']],
    ptKind() { return this.actab === 'suppliers' ? 'supplier' : 'company'; },
    ptNames: { charge: 'Guest’s bill', bill: 'Bill', opening: 'Owed from before', receipt: 'Payment received', payment: 'Payment made', credit: 'Credit note', writeoff: 'Written off' },
    ptStates: { waiting: 'To approve', approved: '', refused: 'Refused', undone: 'Undone' },
    ptControls: { 'std:corporate': 'Company', 'std:government': 'Government office', 'std:agents': 'Travel agent' },
    async loadParties() {
      if (!this.acRules) this.acRules = await this.api('GET', '/accounts/rules').catch(() => null);
      if (this.ptOn) return this.ptOpen(this.pt.id);
      const kind = this.ptKind();
      await this.farList('parties', `/accounts/parties?kind=${kind}&find=${encodeURIComponent(this.ptFind)}`, v => { this.ptList = v; });
      const w = await this.api('GET', '/accounts/parties/0/records?page=1&size=50').catch(() => null);
      this.ptWait = w ? w.items.filter(d => ['bill', 'payment'].includes(d.kind) ? kind === 'supplier' : ['receipt', 'writeoff'].includes(d.kind) ? kind === 'company' : true) : [];
      if (this.ptView === 'ages') await this.ptLoadAges();
      if (this.ptView === 'orders') await this.poLoad();
    },
    async ptLoadAges() {
      if (!this.ptDay) this.ptDay = this.today;
      const a = await this.run(() => this.api('GET', `/accounts/party-ages?kind=${this.ptKind()}&as_of=${this.ptDay}`));
      if (a) this.ptAges = a;
    },
    async ptShow(view) { this.ptView = view; this.poOn = this.poSeen = false; if (view === 'ages') { this.ptAges = null; await this.ptLoadAges(); } if (view === 'orders') await this.poLoad(); if (view === 'unbilled') await this.ubLoad(); },
    async ptAgesCSV() {
      const res = await fetch(BASE + `/accounts/party-ages?format=csv&kind=${this.ptKind()}&as_of=${this.ptDay}`, { headers: { Authorization: 'Bearer ' + this.token } }).catch(() => null);
      await this.saveFile(res, 'Who owes.csv');
    },
    ptStatement(kind = 'pdf') { return this.acFile(`/accounts/parties/${this.pt.id}/statement?format=${kind}&from=${this.ptFrom}&to=${this.ptTo}`, 'Statement.' + kind); },
    async ptOpen(id) {
      const p = await this.run(() => this.api('GET', '/accounts/parties/' + id));
      if (!p) return;
      if (this.pt.id !== id) { this.ptFormOn = this.ptAskOn = false; this.ptFrom = this.today.slice(0, 4) + '-01-01'; this.ptTo = this.today; }
      this.pt = p; this.ptOn = true; this.ptEditOn = false;
      await this.farList('ptdocs', `/accounts/parties/${id}/records?`, v => { this.ptDocs = v; });
    },
    ptBack() { this.ptOn = false; this.ptFormOn = this.ptAskOn = this.ptEditOn = false; this.loadParties(); },
    ptOwes(p) { const k = p.balance_kobo; return k ? (p.kind === 'company' ? (k > 0 ? 'Owes the hotel' : 'Paid ahead') : (k > 0 ? 'The hotel owes' : 'The hotel paid ahead')) : 'Nothing owed'; },
    ptAdd() { this.ptEdit = { id: 0, kind: this.ptKind(), name: '', phone: '', email: '', address: '', tax_no: '', control: 'std:corporate', terms_days: 30, limit: '', note: '', active: true }; this.ptEditOn = true; },
    ptChange() { this.ptEdit = { ...this.pt, limit: (this.pt.limit_kobo / 100).toFixed(2) }; this.ptEditOn = true; window.scrollTo(0, 0); },
    async ptSave() {
      const e = this.ptEdit;
      const p = await this.run(() => this.api('POST', '/accounts/parties', { id: e.id, kind: e.kind, name: e.name, phone: e.phone, email: e.email, address: e.address, tax_no: e.tax_no, control: e.control,
        terms_days: +e.terms_days || 0, limit_kobo: toKobo(e.limit), note: e.note, active: e.active }), 'Account saved');
      if (p) { this.ptEditOn = false; await this.ptOpen(p.id); }
    },
    // What can be written on this account, in the order it is needed.
    ptDoes() {
      return this.pt.kind === 'company'
        ? [['receipt', 'Payment received'], ['credit', 'Credit note'], ['writeoff', 'Never to be paid'], ['opening', 'Owed from before']]
        : [['bill', 'Bill from them'], ['payment', 'Pay them'], ['credit', 'They credited us'], ['opening', 'Owed from before']];
    },
    ptHint() {
      return { receipt: 'Money that reached the hotel. Tick the bills it pays.', payment: 'Money the hotel paid. Tick the bills it pays.', bill: 'Counts as a cost on its date, though it is paid later.',
        credit: this.pt.kind === 'company' ? 'Takes away from what they owe and from income. VAT already charged isn’t changed: ask your accountant.' : 'Goods sent back or a price put right.',
        writeoff: 'Tick the bills. They count as bad debts.', opening: 'A debt from before these books began. It must also be in the opening balances.' }[this.ptForm.kind];
    },
    ptStart(kind) {
      const f = { kind, date: this.today, due: '', amount: '', held: '', account: '', ref: '', memo: '', order: '', settle: {} };
      if (kind === 'receipt' || kind === 'payment') f.account = 'transfer';
      this.ptForm = f; this.ptFormOn = true; this.ptAskOn = false;
    },
    ptAccounts(kind) {
      const a = (this.acNames || []).filter(x => x.active), clearing = ['pos', 'paystack', 'other'];
      if (['receipt', 'payment'].includes(kind)) return [{ type: 'money', list: a.filter(x => x.type === 'money' || clearing.includes(x.key)) }];
      return ['expense', 'cost', 'fixed', 'asset'].map(type => ({ type, list: a.filter(x => x.type === type && !['guests', 'cashdiff', 'std:corporate', 'std:government', 'std:agents', ...clearing].includes(x.key) && !x.key.startsWith('std:dep:')) })).filter(g => g.list.length);
    },
    ptSettles() { return ['receipt', 'payment', 'credit', 'writeoff'].includes(this.ptForm.kind); },
    ptPut() { return Object.values(this.ptForm.settle).reduce((n, v) => n + toKobo(v), 0); },
    ptLeft() { return (this.ptForm.from ? this.ptForm.from.kobo - this.ptForm.from.settled_kobo : toKobo(this.ptForm.amount)) - this.ptPut(); },
    // Ticking a bill fills in what is still open, or what is left of the money.
    ptTick(d, on) {
      const s = this.ptForm.settle, open = d.kobo - d.settled_kobo;
      if (!on) { delete s[d.id]; if (this.ptForm.kind === 'writeoff') this.ptForm.amount = (this.ptPut() / 100).toFixed(2); return; }
      const have = this.ptForm.kind === 'writeoff' || !this.ptForm.from && !toKobo(this.ptForm.amount) ? open : Math.min(open, Math.max(0, this.ptLeft()));
      s[d.id] = (have / 100).toFixed(2);
      if (this.ptForm.kind === 'writeoff') this.ptForm.amount = (this.ptPut() / 100).toFixed(2);
    },
    ptList2() { return Object.entries(this.ptForm.settle).map(([to, v]) => ({ to: +to, kobo: toKobo(v) })).filter(x => x.kobo > 0); },
    ptReady() {
      const f = this.ptForm;
      if (f.from) return this.ptList2().length > 0 && this.ptLeft() >= 0;
      const k = toKobo(f.amount);
      return k > 0 && !!f.date && toKobo(f.held) < k && (!this.ptSettles() || this.ptLeft() >= 0) && (['receipt', 'payment', 'bill'].includes(f.kind) || !!f.memo.trim())
        && (!['receipt', 'payment', 'bill'].includes(f.kind) && !(f.kind === 'credit' && this.pt.kind === 'supplier') || !!f.account) && (f.kind !== 'writeoff' || this.ptList2().length > 0);
    },
    ptMayPost() { return this.has('ledger.post') && !(this.acRules && this.acRules.two_people); },
    async ptSend() {
      const f = this.ptForm, settle = this.ptSettles() ? this.ptList2() : [];
      if (f.from) {
        const p = await this.run(() => this.api('POST', `/accounts/party-records/${f.from.id}/settle`, { settle }), 'Put against the bills');
        if (p) { this.ptFormOn = false; await this.ptOpen(this.pt.id); }
        return;
      }
      const body = { party_id: this.pt.id, kind: f.kind, date: f.date, due_date: f.due, kobo: toKobo(f.amount), held_kobo: toKobo(f.held), account: f.account, their_ref: f.ref, memo: f.memo, order_id: +f.order || 0, settle, approve: this.ptMayPost() };
      const what = JSON.stringify(body);
      if (!this.ptTry || this.ptTry.what !== what) this.ptTry = { what, id: this.tap() };
      const d = await this.run(() => this.api('POST', '/accounts/party-records', { ...body, request_id: this.ptTry.id }));
      if (!d) return;
      this.ptTry = null; this.ptFormOn = false;
      this.toast(d.number + (d.status === 'approved' ? ' is in the books' : ' waits for approval'));
      await this.ptOpen(this.pt.id);
    },
    ptUse(d) { this.ptForm = { kind: d.kind, from: d, settle: {} }; this.ptFormOn = true; },
    ptUsed(id) { return this.pt.settle.filter(s => s.to === id); },
    ptDocName(id) { const d = [...this.ptDocs, ...this.pt.unused, ...this.pt.open].find(x => x.id === id); return d ? d.number : 'a payment'; },
    async ptUnsettle(s) { const p = await this.run(() => this.api('POST', `/accounts/party-settlements/${s.id}/undo`, {}), 'Taken back'); if (p) await this.ptOpen(this.pt.id); },
    ptMayApprove(d) { return this.has('ledger.post') && !(this.acRules && this.acRules.two_people && d.created_by === this.me.id); },
    async ptApprove(d) { if (await this.run(() => this.api('POST', `/accounts/party-records/${d.id}/approve`, {}), d.number + ' is in the books')) await this.loadParties(); },
    async ptDo() {
      const a = this.ptAsk;
      if (await this.run(() => this.api('POST', `/accounts/party-records/${a.id}/${a.what}`, { reason: a.reason }), a.done)) { this.ptAskOn = false; await this.loadParties(); }
    },
    ptEnd(d) { this.ptAsk = d.status === 'waiting' ? { id: d.id, what: 'end', name: 'Refuse ' + d.number, ask: 'Why?', reason: '', done: 'Refused' } : { id: d.id, what: 'end', name: 'Undo ' + d.number, ask: 'Why? It stays on the account, marked, and no longer counts.', reason: '', done: 'Undone' }; this.ptAskOn = true; },
    ptDispute(d) {
      if (d.disputed) { this.ptAsk = { id: d.id, what: 'dispute', name: 'Settled between us', ask: '', reason: '', done: 'No longer disputed' }; return this.ptDo(); }
      this.ptAsk = { id: d.id, what: 'dispute', name: 'Mark ' + d.number + ' as disputed', ask: 'What is wrong with it?', reason: '', done: 'Marked' }; this.ptAskOn = true;
    },

    // ---- orders to suppliers: quantities travel as thousandths ----
    poList: [], poOn: false, poSeen: false, po: { lines: [] }, poOne: { lines: [], party: '', number: '', status: 'waiting' }, poCame: {}, poNote: '', poEndOn: false, poWhy: '', poStock: [], poWho: [], poTry: null,
    poStates: { waiting: 'To approve', approved: 'Ordered', refused: 'Refused', closed: 'Closed' },
    poQty(n) { return (n / 1000).toLocaleString('en-NG', { maximumFractionDigits: 3 }); },
    poUnits(v) { const n = Math.round(parseFloat(String(v || '').replace(/,/g, '').replace('−', '-')) * 1000); return Number.isFinite(n) ? n : 0; },
    async poLoad() { await this.farList('purchases', '/accounts/purchases?party=0', v => { this.poList = v; }); },
    async poStart() {
      const [who, stock] = await Promise.all([this.run(() => this.api('GET', '/accounts/parties?kind=supplier&page=1&size=100')), this.api('GET', '/stock').catch(() => [])]);
      if (!who) return;
      this.poWho = who.items.filter(p => p.active); this.poStock = (Array.isArray(stock) ? stock : stock.items || []).filter(s => s.active);
      this.po = { party: '', account: '', memo: '', wanted: '', lines: [] }; this.poLine(); this.poOn = true; this.poSeen = false;
    },
    poLine() { this.po.lines.push({ id: Math.random(), item: '', name: '', unit: '', qty: '', price: '' }); },
    poPick(l) { const s = this.poStock.find(x => String(x.id) === l.item); if (s) { l.name = s.name; l.unit = s.unit; if (!l.price && s.cost_kobo) l.price = (s.cost_kobo / 100).toFixed(2); } },
    poSum() { return this.po.lines.reduce((n, l) => n + Math.round(this.poUnits(l.qty) * toKobo(l.price) / 1000), 0); },
    poReady() { return !!this.po.party && !!this.po.account && this.po.lines.length > 0 && this.po.lines.every(l => (l.item || l.name.trim()) && this.poUnits(l.qty) > 0); },
    async poSend() {
      const p = this.po, body = { party_id: +p.party, account: p.account, memo: p.memo, wanted_on: p.wanted, approve: this.ptMayPost(),
        lines: p.lines.map(l => ({ stock_item_id: +l.item || 0, name: l.name, unit: l.unit, qty: this.poUnits(l.qty), price_kobo: toKobo(l.price) })) };
      const what = JSON.stringify(body);
      if (!this.poTry || this.poTry.what !== what) this.poTry = { what, id: this.tap() };
      const o = await this.run(() => this.api('POST', '/accounts/purchases', { ...body, request_id: this.poTry.id }));
      if (!o) return;
      this.poTry = null; this.toast(o.number + (o.status === 'approved' ? ' is approved' : ' waits for approval')); this.poOn = false; await this.poLoad(); this.poShow(o);
    },
    async poOpen(id) { const o = await this.run(() => this.api('GET', '/accounts/purchases/' + id)); if (o) this.poShow(o); },
    poShow(o) { this.poOne = o; this.poCame = {}; this.poNote = ''; this.poEndOn = false; this.poWhy = ''; this.poSeen = true; },
    async poDo(what, body, done) { const o = await this.run(() => this.api('POST', `/accounts/purchases/${this.poOne.id}/${what}`, body), done); if (o) { this.poShow(o); await this.poLoad(); } },
    poCameList() { return Object.entries(this.poCame).map(([line, v]) => ({ line: +line, qty: this.poUnits(v) })).filter(x => x.qty); },
    poAll() { for (const l of this.poOne.lines) if (l.qty > l.got) this.poCame[l.id] = String((l.qty - l.got) / 1000); },
    async poBill() {
      const o = this.poOne; await this.ptOpen(o.party_id); this.ptStart('bill');
      Object.assign(this.ptForm, { order: String(o.id), account: o.account, amount: (Math.max(0, o.got_kobo - o.billed_kobo) / 100).toFixed(2) });
    },
    // ---- equipment ----
    eqL: null, eqOn: false, eq: {}, eqGoneOn: false, eqG: {}, eqMonth: '', eqDue: null, eqDueWhy: '',
    eqDeps: { 'std:building': 'building', 'std:furniture': 'furniture', 'std:generator': 'power', 'std:solar': 'power', 'std:aircon': 'aircon', 'std:computers': 'computers', 'std:kitchen': 'kitchen', 'std:laundryeq': 'kitchen', 'std:vehicles': 'vehicles' },
    async loadEquipment() {
      if (!this.acRules) this.acRules = await this.api('GET', '/accounts/rules').catch(() => null);
      const l = await this.run(() => this.api('GET', '/accounts/equipment'));
      if (l) this.eqL = l;
      if (!this.eqMonth) this.eqMonth = addDays(this.today.slice(0, 7) + '-01', -1).slice(0, 7);
      await this.eqLook();
    },
    async eqLook() {
      this.eqDue = null; this.eqDueWhy = '';
      try { this.eqDue = await this.api('GET', '/accounts/depreciation?month=' + this.eqMonth); } catch (e) { this.eqDueWhy = e.message; }
    },
    async eqWrite() {
      const r = await this.run(() => this.api('POST', '/accounts/depreciation', { month: this.eqMonth, post: this.ptMayPost() }));
      if (r) { this.toast(r.journal.number + (r.journal.status === 'posted' ? ' is in the books' : ' waits for approval')); await this.loadEquipment(); }
    },
    eqKinds(dep) { return (this.acNames || []).filter(a => a.active && a.type === 'fixed' && a.key.startsWith('std:dep:') === dep && a.key !== 'std:land' && a.key !== 'std:wip'); },
    eqStart(e) {
      const naira2 = k => k ? (k / 100).toFixed(2) : '';
      this.eq = e ? { ...e, cost: naira2(e.cost_kobo), end: naira2(e.end_kobo), before: naira2(e.before_kobo) }
        : { id: 0, name: '', account: '', dep_account: '', cost: '', end: '', before: '', months: '', first_month: this.today.slice(0, 7), bought_on: this.today, place: '', serial: '', note: '' };
      this.eqOn = true; this.eqGoneOn = false; window.scrollTo(0, 0);
    },
    eqFollow() { this.eq.dep_account = 'std:dep:' + (this.eqDeps[this.eq.account] || 'other'); },
    eqEach() { const e = this.eq, base = toKobo(e.cost) - toKobo(e.end) - toKobo(e.before); return +e.months > 0 && base > 0 ? Math.floor(base / +e.months) : 0; },
    async eqSave(dropped) {
      const e = this.eq, body = { id: e.id, name: e.name, account: e.account, dep_account: e.dep_account, cost_kobo: toKobo(e.cost), end_kobo: toKobo(e.end), before_kobo: toKobo(e.before), months: +e.months || 0,
        first_month: e.first_month, bought_on: e.bought_on, place: e.place, serial: e.serial, note: e.note, dropped: !!dropped };
      if (await this.run(() => this.api('POST', '/accounts/equipment', body), dropped ? 'Taken off the list' : 'Saved')) { this.eqOn = false; await this.loadEquipment(); }
    },
    eqLeave(e) { this.eqG = { id: e.id, name: e.name, worth: e.worth_kobo, date: this.today, amount: '', into: 'transfer', why: '' }; this.eqGoneOn = true; this.eqOn = false; window.scrollTo(0, 0); },
    async eqGone() {
      const g = this.eqG, j = await this.run(() => this.api('POST', `/accounts/equipment/${g.id}/gone`, { date: g.date, kobo: toKobo(g.amount), into: g.into, why: g.why, post: this.ptMayPost() }));
      if (j) { this.toast(j.number + (j.status === 'posted' ? ' is in the books' : ' waits for approval')); this.eqGoneOn = false; await this.loadEquipment(); }
    },
    async eqCSV() { const res = await fetch(BASE + '/accounts/equipment?format=csv', { headers: { Authorization: 'Bearer ' + this.token } }).catch(() => null); await this.saveFile(res, 'Equipment.csv'); },
    // ---- budget ----
    bg: null, bgYear: 0, bgMonth: 0, bgOn: false, bgRows: [], bgNote: '', bgAdd: '',
    async loadBudget() {
      if (!this.acRules) this.acRules = await this.api('GET', '/accounts/rules').catch(() => null);
      const start = this.acRules ? this.acRules.year_month : 1;
      if (!this.bgYear) this.bgYear = +this.today.slice(0, 4) - (+this.today.slice(5, 7) < start ? 1 : 0);
      const b = await this.run(() => this.api('GET', '/accounts/budget?year=' + this.bgYear));
      if (b) { this.bg = b; if (!this.bgOn) this.bgMonth = Math.min(11, Math.max(0, b.months.indexOf(this.today.slice(0, 7)) < 0 ? (b.over ? 11 : 0) : b.months.indexOf(this.today.slice(0, 7)))); }
    },
    bgStep(n) { this.bgYear += n; this.loadBudget(); },
    bgIn(r) { return ['income', 'other_income'].includes(r.type); },
    // One month, and the year up to and with it.
    bgLines() {
      const m = this.bgMonth, sum = a => a.slice(0, m + 1).reduce((n, v) => n + v, 0);
      return this.bg.rows.map(r => ({ key: r.key, name: r.name, income: this.bgIn(r), plan: r.plan[m], actual: r.actual[m], planYear: sum(r.plan), actualYear: sum(r.actual) }));
    },
    bgTotal(income, field) { return this.bgLines().filter(l => l.income === income).reduce((n, l) => n + l[field], 0); },
    // Better than planned is above nought: more income, or less cost.
    bgDiff(l) { return l.income ? l.actualYear - l.planYear : l.planYear - l.actualYear; },
    bgWords(k) { return k ? this.exact(Math.abs(k)) + (k > 0 ? ' better' : ' worse') : 'As planned'; },
    async bgWrite(from) {
      let rows = this.bg.rows;
      if (from === 'last') { const b = await this.run(() => this.api('GET', '/accounts/budget?year=' + (this.bgYear - 1))); if (!b) return; rows = b.rows.map(r => ({ ...r, plan: r.actual.map(v => Math.max(0, v)) })); }
      this.bgRows = rows.filter(r => r.plan.some(Boolean)).map(r => ({ key: r.key, name: r.name, plan: r.plan.map(v => v ? (v / 100).toFixed(2) : '') }));
      this.bgNote = ''; this.bgAdd = ''; this.bgOn = true; window.scrollTo(0, 0);
    },
    bgChoices() { return (this.acNames || []).filter(a => a.active && ['income', 'cost', 'expense', 'other_income', 'other_expense'].includes(a.type) && !this.bgRows.some(r => r.key === a.key)); },
    bgPut() { const a = this.bgChoices().find(x => x.key === this.bgAdd); if (a) this.bgRows.push({ key: a.key, name: a.name, plan: Array(12).fill('') }); this.bgAdd = ''; },
    bgFill(r) { r.plan = r.plan.map(() => r.plan[0]); },
    async bgSave() {
      const b = await this.run(() => this.api('POST', '/accounts/budget', { year: this.bgYear, note: this.bgNote, approve: this.ptMayPost(), rows: this.bgRows.map(r => ({ key: r.key, plan: r.plan.map(toKobo) })) }));
      if (b) { this.toast(b.status === 'approved' ? 'This is the budget now' : 'Sent for approval'); this.bgOn = false; await this.loadBudget(); }
    },
    async bgApprove() { if (await this.run(() => this.api('POST', '/accounts/budget/approve', { year: this.bgYear, version: this.bg.waiting }), 'Approved')) await this.loadBudget(); },
    async bgCSV() { const res = await fetch(BASE + `/accounts/budget?format=csv&year=${this.bgYear}`, { headers: { Authorization: 'Bearer ' + this.token } }).catch(() => null); await this.saveFile(res, 'Budget.csv'); },

    // ---- profit by department ----
    dp: null, dpAt: '', dpRules: null, dpOn: false, dpR: { month: '', spread: 'income', note: '', rows: [] }, dpAdd: '',
    async loadDepartments() {
      if (!this.acRules) this.acRules = await this.api('GET', '/accounts/rules').catch(() => null);
      const { from, to } = this.period(), id = this.acRequest;
      if (!from || !to || to <= from) return this.toast('Choose both dates', true);
      const [d, r] = await Promise.all([this.run(() => this.api('GET', `/accounts/departments?from=${from}&to=${to}`)), this.api('GET', '/accounts/share-rules').catch(() => null)]);
      if (id !== this.acRequest) return;
      if (d) this.dp = d;
      if (r) this.dpRules = r;
    },
    dpMost() { return Math.max(1, ...this.dp.centres.map(c => Math.max(c.income_kobo, c.cost_kobo + c.shared_kobo))); },
    dpBar(k) { return 'width:' + Math.max(0, Math.min(100, 100 * k / this.dpMost())) + '%'; },
    dpToggle(c) { const k = 'x' + c.key; this.dpAt = this.dpAt === k ? '' : k; if (this.dpAt) this.$nextTick(() => { const el = document.getElementById('dp-open'); if (el) el.scrollIntoView({ block: 'nearest', behavior: matchMedia('(prefers-reduced-motion:reduce)').matches ? 'auto' : 'smooth' }); }); },
    dpNone() { return this.dp.centres.find(c => c.key === '') || { cost_kobo: 0, income_kobo: 0 }; },
    dpWaiting() { return this.dpRules && this.dpRules.rules.find(r => r.status === 'waiting'); },
    bpText(bp) { return (bp / 100).toFixed(1).replace(/\.0$/, '') + '%'; },
    dpName(key) { const c = this.dpRules && this.dpRules.centres.find(x => x.key === key); return c ? c.name : 'A department no longer there'; },
    dpAccount(key) { const a = this.dpRules && this.dpRules.accounts.find(x => x.key === key); return a ? a.name : key; },
    // One account's shares in words: Rooms 60%, Pool bar 40%.
    dpShares(rule) {
      const by = {};
      for (const l of rule.lines) (by[l.account] ||= []).push(this.dpName(l.centre) + ' ' + this.bpText(l.bp));
      return Object.entries(by).map(([k, v]) => ({ key: k, name: this.dpAccount(k), text: v.join(', ') }));
    },
    dpStart() {
      const now = this.dpRules.rules.find(r => r.status === 'approved'), rows = {};
      for (const l of now ? now.lines : []) (rows[l.account] ||= { key: l.account, name: this.dpAccount(l.account), pct: {} }).pct[l.centre] = this.bpText(l.bp).slice(0, -1);
      if (!now) for (const l of this.dpNone().lines || []) if (!l.income) rows[l.key] = { key: l.key, name: l.name, pct: {} };
      this.dpR = { month: this.rp.custom ? this.today.slice(0, 7) : this.rp.month, spread: now ? now.spread : 'income', note: '', rows: Object.values(rows) };
      this.dpAdd = ''; this.dpOn = true; window.scrollTo(0, 0);
    },
    dpBP(v) { const n = Math.round(parseFloat(String(v || '0').replace('%', '').replace(',', '.')) * 100); return n > 0 ? n : 0; },
    dpSum(r) { return Object.values(r.pct).reduce((n, v) => n + this.dpBP(v), 0); },
    dpChoices() { return this.dpRules ? this.dpRules.accounts.filter(a => !this.dpR.rows.some(r => r.key === a.key)) : []; },
    dpPut() { const a = this.dpChoices().find(x => x.key === this.dpAdd); if (a) this.dpR.rows.push({ key: a.key, name: a.name, pct: {} }); this.dpAdd = ''; },
    dpReady() { return this.dpR.note.trim() && this.dpR.month && this.dpR.rows.length && this.dpR.rows.every(r => this.dpSum(r) === 10000); },
    async dpSave() {
      const lines = this.dpR.rows.flatMap(r => Object.entries(r.pct).map(([centre, v]) => ({ account: r.key, centre, bp: this.dpBP(v) })).filter(l => l.bp));
      const v = await this.run(() => this.api('POST', '/accounts/share-rules', { from_date: this.dpR.month + '-01', spread: this.dpR.spread, note: this.dpR.note, lines, approve: this.ptMayPost() }));
      if (v) { this.toast(v.status === 'approved' ? 'Costs are shared this way now' : 'Sent for approval'); this.dpOn = false; await this.loadDepartments(); }
    },
    async dpEnd(r, refuse) { if (await this.run(() => this.api('POST', `/accounts/share-rules/${r.id}/end`, { refuse }), refuse ? 'Refused' : 'Approved')) await this.loadDepartments(); },
    async acFile(path, name) { const res = await fetch(BASE + path, { headers: { Authorization: 'Bearer ' + this.token } }).catch(() => null); await this.saveFile(res, name); },
    dpCSV() { const { from, to } = this.period(); return this.acFile(`/accounts/departments?format=csv&from=${from}&to=${to}`, 'Profit by department.csv'); },

    // ---- stock in money, for comparison only ----
    sv: null, svView: 'value', svItems: false, svDel: [], svAll: false, svCost: {}, svCostOn: 0, svCount: null, svLines: [], svNote: '', svOn: false, svSort: null, svParts: {}, svBought: [],
    svWhy: { no_cost: 'A delivery has no cost yet', short: 'More left the store than was there', differs: 'What came and went doesn’t add up to the count', too_much: 'An amount is too large to be right' },
    async loadStockValue() {
      if (!this.acRules) this.acRules = await this.api('GET', '/accounts/rules').catch(() => null);
      const { from, to } = this.period(), id = this.acRequest;
      if (!from || !to || to <= from) return this.toast('Choose both dates', true);
      if (this.svView === 'deliveries') return this.svDeliveries();
      if (this.svView === 'counts') return this.svCounts();
      if (this.svView === 'sorting') return this.svSorting();
      const v = await this.run(() => this.api('GET', `/accounts/stock-value?from=${from}&to=${to}`));
      if (v && id === this.acRequest) this.sv = v;
    },
    svShow(view) { this.svView = view; this.svOn = false; this.svCostOn = 0; return this.loadStockValue(); },
    // Three things have to be done once before the value can be trusted.
    svSteps() {
      const v = this.sv, none = v.unvalued.filter(u => u.why === 'no_cost').length;
      return [
        { name: 'Sort what you keep', hint: 'Say which categories are food, drinks or room supplies, and which costs in the books are goods for the store.', ok: !!v.policy, btn: 'Sort it', go: 'sorting' },
        { name: 'Count the store and sign it', hint: 'Count everything, then write what those goods cost, from the suppliers’ bills.', ok: !!v.starts, btn: 'Sign a count', go: 'counts' },
        { name: 'Give every delivery its cost', hint: none ? (none === 1 ? '1 item waits' : none + ' items wait') + ' for a cost.' : 'Orders bring theirs. For the others, type it from the bill.', ok: !!v.starts && !none, btn: 'Type the costs', go: 'deliveries' },
      ];
    },
    async svStep(s) { await this.svShow(s.go); if (s.go === 'counts') await this.svStart(); },
    svQty(a, unit) { return this.poQty(a.units) + ' ' + (unit || ''); },
    svLost(r) { return r.wasted.kobo + r.missing.kobo - r.found.kobo; },
    svCSV() { const { from, to } = this.period(); return this.acFile(`/accounts/stock-value?format=csv&from=${from}&to=${to}`, 'Stock value.csv'); },
    async svDeliveries() { await this.farList('stockcosts', '/accounts/stock-deliveries?all=' + (this.svAll ? '1' : ''), v => { this.svDel = v; }); },
    svType(d) { this.svCostOn = d.move; this.svCost = { amount: '', note: '', undo: d.known }; },
    async svSave(d) {
      const c = this.svCost;
      if (await this.run(() => this.api('POST', `/accounts/stock-deliveries/${d.move}/cost`, { kobo: toKobo(c.amount), note: c.note, undo: c.undo }), c.undo ? 'Taken back' : 'Saved')) { this.svCostOn = 0; await this.svDeliveries(); }
    },
    async svCounts() { const v = await this.run(() => this.api('GET', '/accounts/stock-openings')); if (v) this.svCount = v; },
    async svStart() { await this.svCounts(); this.svLines = this.svCount.items.map(i => ({ ...i, amount: '' })); this.svNote = ''; this.svOn = true; window.scrollTo(0, 0); },
    svSum() { return this.svLines.reduce((n, l) => n + toKobo(l.amount), 0); },
    svReady() { return this.svNote.trim() && this.svLines.length && this.svLines.every(l => l.units > 0 && String(l.amount).trim() !== ''); },
    async svSign() {
      const v = await this.run(() => this.api('POST', '/accounts/stock-openings', { note: this.svNote, approve: this.ptMayPost(), lines: this.svLines.map(l => ({ item: l.item, units: l.units, kobo: toKobo(l.amount) })) }));
      if (v) { this.toast(v.status === 'approved' ? 'The stock is valued from this count on' : 'Sent for approval'); this.svOn = false; await this.svCounts(); }
    },
    async svEnd(o, refuse) { if (await this.run(() => this.api('POST', `/accounts/stock-openings/${o.id}/end`, { refuse }), refuse ? 'Refused' : 'Approved')) await this.svCounts(); },
    async svSorting() {
      const v = await this.run(() => this.api('GET', '/accounts/stock-policy'));
      if (!v) return;
      const p = v.now || { parts: {}, bought: [] };
      this.svParts = { ...p.parts }; this.svBought = [...p.bought]; this.svSort = v;
    },
    async svSortSave() {
      const v = await this.run(() => this.api('POST', '/accounts/stock-policy', { parts: this.svParts, bought: this.svBought, approve: this.ptMayPost() }));
      if (v) { this.toast(v.status === 'approved' ? 'Saved' : 'Sent for approval'); await this.svSorting(); }
    },
    async svSortApprove() { if (await this.run(() => this.api('POST', `/accounts/stock-policy/${this.svSort.waiting.id}/approve`, {}), 'Approved')) await this.svSorting(); },

    // ---- salaries by department ----
    pay: null, payMonth: '', payRows: [], paySure: '',
    payCols: [['gross_kobo', 'Earned'], ['paye_kobo', 'PAYE'], ['pension_kobo', 'Pension'], ['nhf_kobo', 'Housing fund'], ['advance_kobo', 'Advances taken back'], ['employer_kobo', 'Hotel’s pension share']],
    async loadSalaries() {
      if (!this.acRules) this.acRules = await this.api('GET', '/accounts/rules').catch(() => null);
      if (!this.payMonth) this.payMonth = this.today.slice(0, 7);
      const v = await this.run(() => this.api('GET', '/accounts/payroll?month=' + this.payMonth));
      if (!v) return;
      this.paySure = ''; this.payRows = v.centres.map(c => this.payRow({ centre: c.key, name: c.name })); this.pay = v;
    },
    payRow(l) { const r = { centre: l.centre, name: l.name, people: l.people || '' }; for (const [k] of this.payCols) r[k] = l[k] ? (l[k] / 100).toFixed(2) : ''; return r; },
    payNet(r) { return toKobo(r.gross_kobo) - toKobo(r.paye_kobo) - toKobo(r.pension_kobo) - toKobo(r.nhf_kobo) - toKobo(r.advance_kobo); },
    payTotal(k) { return this.payRows.reduce((n, r) => n + (k === 'net' ? this.payNet(r) : toKobo(r[k])), 0); },
    payReady() { return this.payTotal('gross_kobo') > 0 && this.payRows.every(r => this.payNet(r) >= 0 && (toKobo(r.gross_kobo) > 0 || !this.payCols.some(([k]) => toKobo(r[k])))); },
    async payFile(e) {
      const f = e.target.files[0]; if (!f) return;
      const file = await f.text(), list = await this.run(() => this.api('POST', '/accounts/payroll/read', { file }));
      e.target.value = '';
      if (list) { this.payRows = this.payRows.map(r => this.payRow(list.find(l => l.centre === r.centre) || { centre: r.centre, name: r.name })); this.toast('Read. Check the figures, then save them'); }
    },
    async paySave() {
      const lines = this.payRows.filter(r => toKobo(r.gross_kobo) > 0).map(r => ({ centre: r.centre, people: +r.people || 0, ...Object.fromEntries(this.payCols.map(([k]) => [k, toKobo(r[k])])) }));
      const body = { month: this.payMonth, lines, post: this.ptMayPost(), sure: !!this.paySure };
      let v;
      this.busy = true;
      try { v = await this.api('POST', '/accounts/payroll', body); } catch (e) { if (e.code === 'needs_confirm') this.paySure = e.message; else this.toast(e.message, true); } finally { this.busy = false; }
      if (v) { this.toast(v.journal.number + (v.journal.status === 'posted' ? ' is in the books' : ' waits for approval')); await this.loadSalaries(); }
    },

    // ---- what came without a bill ----
    ub: null, ubDay: '',
    async ubLoad() { if (!this.ubDay) this.ubDay = this.today; const v = await this.run(() => this.api('GET', '/accounts/unbilled?as_of=' + this.ubDay)); if (v) this.ub = v; },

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
