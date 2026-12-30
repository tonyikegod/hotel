// The owner dashboard's Guest help tab (T188): what guests ask from their
// booking page, and the answers. Kept apart from owner.js; see owner_page.js.
const HP_MARKS = { took: 'It is yours', gave_back: 'Given back', urgent: 'Marked urgent', not_urgent: 'No longer urgent' };
function ownerHelp() {
  return {
    hp: { items: [], page: 1, size: 20, total: 0 }, hpShow: 'open', hpOne: null, hpText: '', hpOnce: '',
    async loadHelp(current) {
      const d = await this.api('GET', '/help?show=' + this.hpShow + '&page=' + this.hp.page);
      if (!current()) return;
      if (!Array.isArray(d?.items)) throw new Error('Incomplete list');
      this.hp = d;
    },
    async hpList() { try { await this.loadHelp(() => this.tab === 'help'); await this.loadStatus(); } catch (e) { this.toast(e.message, true); } },
    hpPick(show) { this.hpShow = show; this.hp.page = 1; this.hpOne = null; this.hpList(); },
    hpGo(page) { this.hp.page = page; this.hpList(); },
    hpWord(r) { return r.status === 'waiting_hotel' ? (r.late ? 'Late: answer now' : 'Waiting for you') : { looking: 'You are looking', waiting_guest: 'Answered', resolved: 'Sorted out', closed: 'Closed' }[r.status]; },
    hpTone(r) { return r.late ? 'bad' : r.status === 'waiting_hotel' ? 'warn' : ''; },
    async hpOpen(id) {
      try {
        this.hpOne = await this.api('GET', '/help/' + id);
        this.hpText = ''; this.hpOnce = crypto.randomUUID();
        this.$nextTick(() => { const el = document.getElementById('hp-one'); if (el) { el.focus({ preventScroll: true }); el.scrollIntoView({ block: 'nearest' }); } });
      } catch (e) { this.toast(e.message, true); }
    },
    async hpNewLink() {
      if (!confirm('Replace this guest’s private link? The one they have now stops working. The new one goes to the phone or email on the booking.')) return;
      this.busy = true;
      try { const r = await this.api('POST', '/help/new-link', { ref: this.hpOne.request.ref }); this.toast(r.told ? 'Done. The guest gets the new link by message.' : 'Done, but we could not message this guest. They can use Find my booking on your page.'); }
      catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    HP_MARKS,
    // A long conversation opens at its newest lines.
    async hpEarlier() {
      const one = this.hpOne;
      try { const r = await this.api('GET', '/help/' + one.request.id + '?before=' + one.log[0].id); if (this.hpOne === one) { one.log = [...r.log, ...one.log]; one.earlier = r.earlier; } }
      catch (e) { this.toast(e.message, true); }
    },
    // The words stay in the box when sending fails, and sending again with
    // the same number can't make two answers.
    async hpSend(what) {
      if (this.busy) return;
      this.busy = true;
      try {
        const r = await this.api('POST', '/help/' + this.hpOne.request.id, { rev: this.hpOne.request.rev, do: what, words: this.hpText, once: this.hpOnce });
        this.hpOne = r; if (!HP_MARKS[what]) this.hpText = ''; this.hpOnce = crypto.randomUUID();
        this.toast(HP_MARKS[what] || (what === 'note' ? 'Note saved' : what === 'looking' ? 'The guest can see you are looking into it' : r.told ? 'Sent. The guest gets a message to read it.' : 'Saved on their booking page. We could not message this guest, so please call them.'));
        await this.hpList();
      } catch (e) {
        this.toast(e.message, true);
        if (/while you had this open/.test(e.message)) { const words = this.hpText; await this.hpOpen(this.hpOne.request.id); this.hpText = words; }
      } finally { this.busy = false; }
    },
  };
}
