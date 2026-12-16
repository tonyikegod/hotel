// The owner dashboard's Bank transfers tab (T73): the hotel's own account,
// and the transfers guests say they have made. Kept apart from owner.js; see
// owner_page.js.
function ownerTransfers() {
  return {
    tr: null, trSaved: {}, trPassword: '',
    async loadTransfers() {
      const d = await this.api('GET', '/transfers');
      for (const x of d.items) x.amount = String(x.due_kobo / 100);
      this.trSaved = { ...d.account }; this.trPassword = ''; this.tr = d;
    },
    trState(x) {
      return { waiting: 'Guest has not paid yet', check: 'Guest says paid: check your bank', received: 'Confirming with the hotel', confirmed: 'Received, booking confirmed',
        refund_needed: 'Refund the guest', expired: 'Time ran out, room released', not_received: 'Not received, room released' }[x.state] || x.state;
    },
    trNote(x) {
      const t = fmtTime;
      return { waiting: 'Has until ' + t(x.pay_by) + ' to pay. The room is released after that.', check: 'Reported ' + t(x.claimed_at) + '. Look in your bank account: a picture can be faked. The room is kept until you answer, for up to a day after ' + t(x.pay_by) + '.',
        received: 'The hotel computer is offline. This finishes by itself when it is back.', refund_needed: 'The room was taken before the money was confirmed. Send the money back, or offer another room.',
        expired: 'If the money came late, you can still confirm it.', not_received: 'If the money came late, you can still confirm it.' }[x.state] || 'Booked ' + t(x.created_at);
    },
    trMoved() { return ['bank', 'account_number', 'account_name'].some(k => (this.tr.account[k] || '').trim() !== (this.trSaved[k] || '')); },
    async trDo(call, msg) {
      this.busy = true;
      try { const r = await call(); this.toast(typeof msg === 'function' ? msg(r) : msg); await this.loadTransfers(); await this.loadStatus(); }
      catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    trReceived(x) {
      const kobo = Math.round(Number(String(x.amount).replace(/,/g, '')) * 100);
      if (!(kobo > 0)) return this.toast('Enter the amount that arrived', true);
      if (!confirm('Is ' + naira(kobo) + ' in your bank account now? This confirms booking ' + x.booking_ref + ' and texts ' + x.guest_name + '.')) return;
      return this.trDo(() => this.api('POST', '/transfers/' + x.id + '/received', { amount_kobo: kobo }), r => ({ confirmed: 'Booking confirmed. The guest gets an SMS.', refund_needed: 'The room was already taken. Please refund the guest.' }[r.state] || 'Saved. It finishes when the hotel is online.'));
    },
    trNot(x) {
      if (!confirm('Release the room for booking ' + x.booking_ref + '? The guest is told by SMS that no transfer was seen.')) return;
      return this.trDo(() => this.api('POST', '/transfers/' + x.id + '/not-received', {}), 'Room released');
    },
    trSave() {
      const a = this.tr.account;
      return this.trDo(() => this.api('POST', '/transfers/account', { enabled: !!a.enabled, bank: a.bank, account_number: a.account_number, account_name: a.account_name, hours: Number(a.hours), password: this.trPassword }),
        r => r.enabled ? 'Saved. Guests can now pay by bank transfer.' : 'Saved. Bank transfer is off.');
    },
    trReceipts(on) { return this.trDo(() => this.api('POST', '/receipt-sms', { on }), on ? 'Receipts are on' : 'Receipts are off'); },
  };
}
