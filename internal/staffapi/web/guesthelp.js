// Guests who ask for help from their booking page (#/guesthelp, T190).
// Loaded with guesthelp.html when first opened. The requests are kept on
// ghms.ng, so on a hotel PC this screen needs the internet.
const GH_MARKS = { took: 'It is yours', gave_back: 'Given back', urgent: 'Marked urgent', not_urgent: 'No longer urgent' };
function guestHelpPage() {
  return {
    gh: null, ghState: 'loading', ghError: '', ghShow: 'open', ghPageNo: 1, ghOne: null, ghText: '', ghOnce: '', ghRef: '',
    async loadGuestHelp() {
      if (!this.gh) this.ghState = 'loading';
      try {
        this.gh = await this.send('GET', '/help?show=' + this.ghShow + '&page=' + this.ghPageNo);
        this.ghState = 'ready'; this.ghError = '';
      } catch (e) {
        if (this.gh) { this.toast(e.message, true); return; }
        this.ghError = e.message; this.ghState = e.status === 503 || e.network ? 'offline' : 'error';
      }
    },
    ghPick(show) { this.ghShow = show; this.ghPageNo = 1; this.ghOne = null; this.loadGuestHelp(); },
    ghGo(n) { this.ghPageNo = n; this.loadGuestHelp(); },
    ghWord(r) { return r.status === 'waiting_hotel' ? (r.late ? 'Late: answer now' : 'Waiting for us') : { looking: 'We are looking', waiting_guest: 'Answered', resolved: 'Sorted out', closed: 'Closed' }[r.status]; },
    GH_MARKS,
    ghWho(l) { return GH_MARKS[l.did] ? l.by || 'ghms.ng support' : l.private ? 'Private note' + (l.by ? ' by ' + l.by : '') : { guest: 'Guest', hotel: l.by || 'Hotel', ghms: 'ghms.ng support' }[l.who]; },
    ghSaid(l) { return l.words || { looking: 'Said we are looking into it.', solved: 'Closed the request.', ghms_asked: 'Asked ghms.ng to look too.', took: 'took this request', gave_back: 'gave it back', urgent: 'marked it urgent', not_urgent: 'took off the urgent mark' }[l.did] || ''; },
    async ghOpen(id) {
      const r = await this.run(() => this.send('GET', '/help/' + id));
      if (!r) return;
      this.ghOne = r; this.ghText = ''; this.ghOnce = requestID();
      this.$nextTick(() => { const el = document.getElementById('gh-one'); if (el) { el.focus({ preventScroll: true }); el.scrollIntoView({ block: 'nearest' }); } });
    },
    ghMe() { return (this.me?.full_name || '').trim() || this.me?.username; },
    // A long conversation opens at its newest lines.
    async ghEarlier() {
      const one = this.ghOne, r = await this.run(() => this.send('GET', '/help/' + one.request.id + '?before=' + one.log[0].id));
      if (r && this.ghOne === one) { one.log = [...r.log, ...one.log]; one.earlier = r.earlier; }
    },
    // The words stay in the box when sending fails, and the same number goes
    // with them again, so an answer that did arrive isn't sent twice.
    async ghSend(what) {
      if (this.busy) return;
      this.busy = true;
      try {
        const r = await this.api('POST', '/help/' + this.ghOne.request.id, { rev: this.ghOne.request.rev, do: what, words: this.ghText, once: this.ghOnce });
        this.ghOne = r; if (!GH_MARKS[what]) this.ghText = ''; this.ghOnce = requestID();
        this.toast(GH_MARKS[what] || (what === 'note' ? 'Note saved' : what === 'looking' ? 'The guest can see we are looking into it' : r.told ? 'Sent. The guest gets a message to read it.' : 'Saved on their booking page. We could not message this guest, so please call them.'));
        await this.loadGuestHelp(); this.refreshStatus();
      } catch (e) {
        this.toast(e.message, true);
        if (/while you had this open/.test(e.message)) { const words = this.ghText; this.busy = false; await this.ghOpen(this.ghOne.request.id); this.ghText = words; }
      } finally { this.busy = false; }
    },
    async ghNewLink() {
      const ref = this.ghRef.trim();
      if (!ref || !await this.confirmAsk('Replace the link of ' + ref.toUpperCase() + '?', { body: 'The link the guest has now stops working. A new one is sent to the phone or email on the booking.', yes: 'Replace the link' })) return;
      const r = await this.run(() => this.api('POST', '/help/new-link', { ref }));
      if (!r) return;
      this.ghRef = '';
      this.toast(r.told ? 'Done. ' + r.guest + ' gets the new link by message.' : 'Done, but we could not message ' + r.guest + '. They can get the new link from “Find my booking” on your page.');
    },
  };
}
