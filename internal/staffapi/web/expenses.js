// Expenses (#/expenses) and the Profit tab of Reports (T20). Kept apart from
// app.js; joined into the app with one line (...expensesPage()).
function expensesPage() {
  return {
    ex: null, exList: [], exReport: null, exCats: [], exMonth: '', exVoid: null,

    async loadExpenses() {
      if (!this.exMonth) this.exMonth = this.today.slice(0, 7);
      if (!this.ex) this.newExpense();
      this.exCats = (await this.api('GET', '/expenses/categories').catch(() => null)) || this.exCats;
      const { from, to } = this.exPeriod();
      const q = `?from=${from}&to=${to}`;
      this.exList = (await this.run(() => this.api('GET', '/expenses' + q))) || [];
      this.exReport = this.has('report.view') ? await this.api('GET', '/reports/expenses' + q).catch(() => null) : null;
    },
    exPeriod() {
      const from = this.exMonth + '-01';
      const d = new Date(from + 'T00:00:00Z'); d.setUTCMonth(d.getUTCMonth() + 1);
      return { from, to: d.toISOString().slice(0, 10) };
    },
    newExpense() {
      this.ex = { date: this.today, category: '', description: '', amount: '', method: 'cash', paid_by: '', receipt_ref: '' };
    },
    async addExpense() {
      const e = this.ex;
      const body = { date: e.date, category: e.category, description: e.description, amount_kobo: toKobo(e.amount),
        method: e.method, paid_by: e.paid_by, receipt_ref: e.receipt_ref };
      const saved = await this.run(() => this.api('POST', '/expenses', body), naira(toKobo(e.amount)) + ' recorded');
      if (saved) { this.newExpense(); this.ex.date = saved.date; this.loadExpenses(); }
    },
    async voidExpense() {
      const v = this.exVoid;
      const ok = await this.run(() => this.api('POST', `/expenses/${v.id}/void`, { reason: v.reason }), 'Expense voided');
      if (ok) { this.exVoid = null; this.loadExpenses(); }
    },
    async downloadExpenses() {
      const { from, to } = this.exPeriod();
      const res = await fetch(BASE + `/reports/csv/expenses?from=${from}&to=${to}`,
        { headers: { Authorization: 'Bearer ' + this.token } }).catch(() => null);
      if (!res || !res.ok) { this.toast('The download failed. Check the connection to the hotel server.', true); return; }
      const a = document.createElement('a');
      a.href = URL.createObjectURL(await res.blob());
      a.download = 'Expenses ' + this.monthName(from) + '.csv';
      document.body.appendChild(a); a.click(); a.remove();
      setTimeout(() => URL.revokeObjectURL(a.href), 2000);
    },

    // ---- Reports → Profit ----
    // Bars for the twelve months, sized against the biggest profit or loss.
    profitBar(m, months) {
      const top = Math.max(1, ...months.map(x => Math.abs(x.profit_kobo)));
      return Math.round(100 * Math.abs(m.profit_kobo) / top);
    },
    monthLabel(ym) { return new Date(ym + '-01T00:00:00Z').toLocaleDateString('en-GB', { month: 'short', year: 'numeric', timeZone: 'UTC' }); },
  };
}
