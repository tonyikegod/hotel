// The owner dashboard's Subscription tab (T04). Kept apart from owner.js;
// see owner_page.js.
const BILL_STATES = { free: 'Free, no end date', trial: 'Free trial', active: 'Paid', past_due: 'Payment due', suspended: 'Unpaid: online booking suspended' };
function ownerBilling() {
  return {
    bill: null,
    unpaid() { return this.st && this.st.tenant.billing_state === 'suspended'; },
    billState(s) { return BILL_STATES[s] || label(s); },
    async loadBilling() { try { this.bill = await this.api('GET', '/billing'); } catch (e) { this.toast(e.message, true); } },
    async payBill(months) {
      this.busy = true;
      try { const r = await this.api('POST', '/billing/pay', { months }); window.location.href = r.url; }
      catch (e) { this.toast(e.message, true); this.busy = false; }
    },
    async setAuto(on, yearly) {
      try { await this.api('POST', '/billing/auto', yearly === undefined ? { on } : { on, yearly }); this.toast(on ? 'Your card will be charged automatically' : 'Automatic payment switched off'); await this.loadBilling(); }
      catch (e) { this.toast(e.message, true); }
    },
    async forgetCard() {
      try { await this.api('POST', '/billing/forget-card'); this.toast('Card removed'); await this.loadBilling(); }
      catch (e) { this.toast(e.message, true); }
    },
    // After Paystack sends the owner back: ?billing=paid|failed|pending|duplicate|unknown
    billingReturn() {
      const r = new URLSearchParams(location.search).get('billing');
      if (!r) return;
      history.replaceState(null, '', '/owner/#billing');
      const msg = { paid: ['Payment received. Thank you!'], failed: ['The payment did not go through. Please try again.', true],
        pending: ['Payment not confirmed yet. It will show here as soon as Paystack confirms it.'],
        duplicate: ['This bill was already paid. The second payment will be refunded.', true], unknown: ['Payment not found.', true] }[r];
      if (msg) this.toast(msg[0], msg[1]);
      this.tab = 'billing';
    },
  };
}
