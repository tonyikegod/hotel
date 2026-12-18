// The owner dashboard's Bank transfers tab (T73): the hotel's own account,
// and the transfers guests say they have made. Kept apart from owner.js; see
// owner_page.js.
function ownerTransfers() {
  return {
    asks: [],
    async loadAsks() { this.asks = await this.api('GET', '/cancel-requests'); },
    async askDone(ref) { try { this.asks = await this.api('POST', '/cancel-requests', { ref }); this.toast('Taken off the list'); await this.loadStatus(); } catch (e) { this.toast(e.message, true); } },
    tr: null, trSaved: {}, trPassword: '',
    async loadTransfers() {
      const d = await this.api('GET', '/transfers');
      for (const x of d.items) x.amount = String(x.due_kobo / 100);
      this.trSaved = { ...d.account }; this.trPassword = '';
      if (!d.account.account_number) d.account.enabled = true; // adding an account means using it
      this.tr = d;
    },
    trOpen() { return this.tr.items.filter(x => ['waiting', 'check', 'received'].includes(x.state)); },
    trDone() { return this.tr.items.filter(x => !['waiting', 'check', 'received'].includes(x.state)); },
    trState(x) {
      return { waiting: 'Not paid yet', check: 'Check your bank', received: 'Confirming', confirmed: 'Received', refund_needed: 'Refund this guest',
        expired: 'Not paid in time', not_received: 'Not received', cancelled: 'Cancelled by guest' }[x.state] || x.state;
    },
    trNote(x) {
      return { waiting: 'Has until ' + fmtTime(x.pay_by) + '.', check: 'Guest says paid, ' + fmtTime(x.claimed_at) + '. Trust your bank account, not a picture.',
        received: 'Finishes by itself when the hotel computer is back online.' }[x.state] || '';
    },
    trTime(x) { return this.trDo(() => this.api('POST', '/transfers/' + x.id + '/more-time', {}), r => 'The guest now has until ' + fmtTime(r.pay_by)); },
    trAgain(x) { return this.trDo(() => this.api('POST', '/transfers/' + x.id + '/resend', {}), 'SMS on its way'); },
    async trCSV() {
      this.busy = true;
      try {
        const res = await fetch('/owner/api/transfers.csv?month=' + this.month, { headers: { Authorization: 'Bearer ' + this.token } });
        if (!res.ok) throw new Error((await res.json().catch(() => ({}))).error || 'Download failed');
        const a = document.createElement('a'); a.href = URL.createObjectURL(await res.blob()); a.download = 'bank-transfers-' + this.month + '.csv'; a.click();
        setTimeout(() => URL.revokeObjectURL(a.href), 60000);
      } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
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
