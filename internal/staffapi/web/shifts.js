// Cash shifts and the cashier close-out (#/shifts, T16). Kept apart from
// app.js; joined into the app with one line (...shiftsPage()).
function shiftsPage() {
  return {
    shift: null, shiftList: [], shiftView: null, outList: [], sOpen: { float: '' },
    sReview: '', sDecision: '',
    async reviewShift() {
      const s = await this.run(() => this.api('POST', `/shifts/${this.shiftView.id}/review`, { decision: this.sDecision, note: this.sReview }), 'Decision saved');
      if (s) { this.shiftView = s; this.sReview = ''; }
    },
    sClose: { cash: '', pos: '', transfer: '', note: '', err: '' },

    async loadShifts() {
      const r = await this.api('GET', '/shifts/current').catch(() => null);
      this.shift = r ? r.shift : null;
      await this.farList('shiftlist', '/shifts', v => { this.shiftList = v; });
      this.outList = [];
      if (this.has('shift.all')) await this.farList('outside', '/shifts/outside', v => { this.outList = v; });
      this.shiftView = null;
      this.sClose = { cash: '', pos: '', transfer: '', note: '', err: '' };
    },
    kobo(v) {
      const s = String(v ?? '').replace(/,/g, '').trim();
      if (s === '') return null;
      const n = Math.round(parseFloat(s) * 100);
      return Number.isFinite(n) && n >= 0 ? n : NaN;
    },
    async openShift() {
      const f = this.kobo(this.sOpen.float) ?? 0;
      if (Number.isNaN(f)) { this.toast('Enter the float in naira', true); return; }
      if (await this.run(() => this.api('POST', '/shifts', { float_kobo: f }), 'Shift opened')) { this.sOpen.float = ''; this.loadShifts(); }
    },
    // A shift the page is showing: the open one, or one picked from the list.
    async viewShift(id) { this.shiftView = await this.run(() => this.api('GET', '/shifts/' + id)); },
    async closeShift(s) {
      const c = this.sClose;
      c.err = '';
      const cash = this.kobo(c.cash), pos = this.kobo(c.pos), transfer = this.kobo(c.transfer);
      if (cash === null || [cash, pos, transfer].some(v => Number.isNaN(v))) { c.err = 'Enter the cash you counted, in naira.'; return; }
      this.busy = true;
      try {
        const done = await this.api('POST', `/shifts/${s.id}/close`,
          { counted_cash_kobo: cash, counted_pos_kobo: pos, counted_transfer_kobo: transfer, note: c.note });
        this.toast('Shift closed');
        await this.loadShifts();
        this.shiftView = done;
      } catch (e) { c.err = e.message; }
      finally { this.busy = false; }
    },
    diffWords(d) {
      if (d === null || d === undefined) return 'not counted';
      if (d === 0) return 'balances';
      return naira(Math.abs(d)) + (d < 0 ? ' short' : ' over');
    },
    methodName(m) { return { cash: 'Cash', pos: 'Card (POS)', transfer: 'Transfer', other: 'Other', paystack: 'Paystack' }[m] || m; },
  };
}
