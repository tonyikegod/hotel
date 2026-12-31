// Charging a guest's bill to a company that pays later (T222), on the booking
// page. The companies' own accounts are under Accounts (accounts.js).
function companyDesk() {
  return {
    coOn: false, coList: [], co: { id: '', amount: '', ref: '', memo: '', over: false }, coTry: null,
    coMay() { const f = this.folio; return !!f && this.has('company.charge') && f.balance_kobo > 0 && ['checked_in', 'checked_out'].includes(f.booking.status); },
    async coOpen() {
      const list = await this.run(() => this.api('GET', '/companies'));
      if (!list) return;
      this.coList = list;
      this.co = { id: list.length === 1 ? String(list[0].id) : '', amount: String(this.folio.balance_kobo / 100), ref: '', memo: '', over: false };
      this.coOn = true;
    },
    coOne() { return this.coList.find(x => String(x.id) === String(this.co.id)); },
    coOver() { const c = this.coOne(); return !!c && toKobo(this.co.amount) > c.left_kobo; },
    coReady() { return !!this.coOne() && toKobo(this.co.amount) > 0 && (!this.coOver() || this.has('ledger.post') && this.co.over && !!this.co.memo.trim()); },
    async coCharge() {
      const c = this.co, kobo = toKobo(c.amount), what = [this.param, c.id, kobo, c.ref].join('|');
      if (!this.coTry || this.coTry.what !== what) this.coTry = { what, id: this.tap() };
      const name = this.coOne().name;
      const f = await this.run(() => this.api('POST', `/bookings/${this.param}/company`, { company: +c.id, kobo, their_ref: c.ref, memo: c.memo, over: c.over, request_id: this.coTry.id }), naira(kobo) + ' charged to ' + name);
      if (!f) return;
      this.coTry = null; this.coOn = false; this.folio = f;
      this.line.amount = f.balance_kobo > 0 ? String(f.balance_kobo / 100) : '';
    },
  };
}
