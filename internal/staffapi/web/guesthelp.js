// Guests who ask for help from their booking page (#/guesthelp, T190).
// Loaded with guesthelp.html when first opened. The requests are kept on
// ghms.ng, so on a hotel PC this screen needs the internet.
const GH_MARKS = { took: 'It is yours', gave_back: 'Given back', urgent: 'Marked urgent', not_urgent: 'No longer urgent' };
function guestHelpPage() {
  return {
    gh: null, ghState: 'loading', ghError: '', ghShow: 'open', ghPageNo: 1, ghListAsk: 0,
    ghOne: null, ghSelected: 0, ghDetailAsk: 0, ghDetailLoading: false, ghDetailError: '',
    ghText: '', ghMode: 'reply', ghNotice: '', ghPending: null, ghSending: false, ghEarlierLoading: false, ghPrompt: false, ghRef: '',
    // Guest conversations and drafts are session memory only; discard them on logout.
    ghReset() {
      this.ghListAsk++; this.ghDetailAsk++;
      this.gh = null; this.ghState = 'loading'; this.ghError = ''; this.ghShow = 'open'; this.ghPageNo = 1;
      this.ghOne = null; this.ghSelected = 0; this.ghDetailLoading = false; this.ghDetailError = '';
      this.ghText = ''; this.ghMode = 'reply'; this.ghNotice = ''; this.ghPending = null;
      this.ghSending = false; this.ghEarlierLoading = false; this.ghPrompt = false; this.ghRef = '';
    },
    ghLocked() { return this.ghSending || !!this.ghPending || this.ghPrompt; },
    ghCanWrite() { return !!this.ghOne && !this.ghLocked() && !this.ghDetailLoading && !this.ghDetailError && !this.ghEarlierLoading; },
    async loadGuestHelp() {
      const ask = ++this.ghListAsk, token = this.token, show = this.ghShow, page = this.ghPageNo;
      this.ghState = 'loading'; this.ghError = '';
      try {
        const r = await this.send('GET', '/help?show=' + show + '&page=' + page);
        if (ask !== this.ghListAsk || token !== this.token) return;
        this.gh = r; this.ghState = 'ready';
      } catch (e) {
        if (ask !== this.ghListAsk || token !== this.token) return;
        this.ghError = e.message; this.ghState = e.status === 503 || e.network ? 'offline' : 'error';
      }
    },
    async ghDiscardDraft() {
      if (this.ghLocked()) return false;
      if (!this.ghText.trim()) return true;
      const token = this.token; this.ghPrompt = true;
      try {
        const discard = await this.confirmAsk('Discard the unsent message?', { body: 'Your draft has not been saved or sent.', yes: 'Discard draft', no: 'Keep editing', danger: true });
        return token === this.token && !!discard;
      } finally { if (token === this.token) this.ghPrompt = false; }
    },
    ghClearDetail() {
      this.ghDetailAsk++; this.ghOne = null; this.ghSelected = 0;
      this.ghDetailLoading = false; this.ghDetailError = ''; this.ghEarlierLoading = false;
      this.ghText = ''; this.ghMode = 'reply'; this.ghNotice = '';
    },
    async ghPick(show) {
      if (show === this.ghShow) return;
      if (!await this.ghDiscardDraft()) return;
      this.ghClearDetail(); this.ghShow = show; this.ghPageNo = 1; return this.loadGuestHelp();
    },
    ghGo(n) { if (this.ghLocked() || this.ghState !== 'ready') return; this.ghPageNo = n; return this.loadGuestHelp(); },
    async ghChangeMode(mode) {
      if (!this.ghCanWrite() || mode === this.ghMode) return;
      if (!await this.ghDiscardDraft()) return;
      this.ghText = ''; this.ghMode = mode;
    },
    ghWord(r) { return r.status === 'waiting_hotel' ? (r.late ? 'Late: answer now' : 'Waiting for us') : { looking: 'We are looking', waiting_guest: 'Answered', resolved: 'Sorted out', closed: 'Closed' }[r.status]; },
    GH_MARKS,
    ghWho(l) { return GH_MARKS[l.did] ? l.by || 'ghms.ng support' : l.private ? 'Private note' + (l.by ? ' by ' + l.by : '') : { guest: 'Guest', hotel: l.by || 'Hotel', ghms: 'ghms.ng support' }[l.who]; },
    ghSaid(l) { return l.words || { looking: 'Said we are looking into it.', solved: 'Closed the request.', ghms_asked: 'Asked ghms.ng to look too.', took: 'took this request', gave_back: 'gave it back', urgent: 'marked it urgent', not_urgent: 'took off the urgent mark' }[l.did] || ''; },
    async ghOpen(id) {
      if (this.ghLocked()) return;
      if (id === this.ghSelected) return this.ghFetchDetail(id);
      if (!await this.ghDiscardDraft()) return;
      this.ghClearDetail(); this.ghSelected = id;
      return this.ghFetchDetail(id);
    },
    async ghClose() {
      if (!await this.ghDiscardDraft()) return;
      const id = this.ghSelected; this.ghClearDetail();
      this.$nextTick(() => document.getElementById('gh-item-' + id)?.focus());
    },
    async ghFetchDetail(id, internal = false) {
      if (!id || (!internal && this.ghLocked())) return;
      const ask = ++this.ghDetailAsk, token = this.token;
      this.ghDetailLoading = true; this.ghDetailError = ''; this.ghEarlierLoading = false;
      try {
        const r = await this.send('GET', '/help/' + id);
        if (ask !== this.ghDetailAsk || token !== this.token || this.ghSelected !== id) return;
        this.ghOne = r;
        if (r.request.status === 'closed' && !this.ghText.trim()) this.ghMode = 'note';
        this.$nextTick(() => {
          const el = document.getElementById('gh-one'), talk = document.getElementById('gh-talk');
          if (el) { el.focus({ preventScroll: true }); el.scrollIntoView({ block: 'nearest' }); }
          if (talk) talk.scrollTop = talk.scrollHeight;
        });
      } catch (e) {
        if (ask === this.ghDetailAsk && token === this.token) this.ghDetailError = e.message || 'Could not open the conversation.';
      } finally { if (ask === this.ghDetailAsk && token === this.token) this.ghDetailLoading = false; }
    },
    ghMe() { return (this.me?.full_name || '').trim() || this.me?.username; },
    async ghEarlier() {
      if (!this.ghCanWrite() || !this.ghOne.log.length || !this.ghOne.earlier) return;
      const one = this.ghOne, token = this.token, ask = this.ghDetailAsk;
      this.ghEarlierLoading = true;
      try {
        const r = await this.send('GET', '/help/' + one.request.id + '?before=' + one.log[0].id);
        if (this.ghOne !== one || token !== this.token || ask !== this.ghDetailAsk) return;
        const talk = document.getElementById('gh-talk'), oldHeight = talk?.scrollHeight || 0, oldTop = talk?.scrollTop || 0;
        const known = new Set(one.log.map(l => l.id));
        one.log = [...r.log.filter(l => !known.has(l.id)), ...one.log]; one.earlier = r.earlier;
        this.$nextTick(() => { if (talk) talk.scrollTop = oldTop + talk.scrollHeight - oldHeight; });
      } catch (e) { if (token === this.token && ask === this.ghDetailAsk) this.toast(e.message, true); }
      finally { if (token === this.token && ask === this.ghDetailAsk) this.ghEarlierLoading = false; }
    },
    // Retry only the exact action/body/revision/once that may have arrived.
    // Changing its words or action after a lost response can silently lose a reply.
    ghSend(what) {
      if (!this.ghCanWrite()) return;
      const isText = ['wrote', 'resolved', 'note'].includes(what);
      if (isText && (!this.ghText.trim() || (what === 'note') !== (this.ghMode === 'note'))) return;
      if (this.ghOne.request.status === 'closed' && what !== 'note') return;
      if (!isText && !GH_MARKS[what] && what !== 'looking') return;
      this.ghPending = {
        id: this.ghOne.request.id,
        body: { rev: this.ghOne.request.rev, do: what, words: isText ? this.ghText : '', once: requestID() },
        uncertain: false,
      };
      return this.ghSubmitPending();
    },
    async ghSubmitPending() {
      if (!this.ghPending || this.ghSending) return;
      const action = this.ghPending, token = this.token, what = action.body.do;
      this.ghSending = true; this.ghNotice = '';
      try {
        const r = await this.api('POST', '/help/' + action.id, action.body);
        if (token !== this.token || this.ghPending !== action) return;
        this.ghOne = r;
        if (['wrote', 'resolved', 'note'].includes(what)) this.ghText = '';
        this.ghPending = null;
        this.ghNotice = action.uncertain ? 'Action confirmed. Review the conversation and message delivery status.' :
          GH_MARKS[what] || (what === 'note' ? 'Private note saved' : what === 'looking' ? 'The guest can see we are looking into it' : r.told ? 'Answer saved; a message to the guest has been queued.' : 'Answer saved on the booking page. Check the message status or call the guest.');
        this.toast(this.ghNotice);
        this.$nextTick(() => { const el = document.getElementById('gh-talk'); if (el) el.scrollTop = el.scrollHeight; });
        this.loadGuestHelp(); this.refreshStatus();
      } catch (e) {
        if (token !== this.token || this.ghPending !== action) return;
        // A transport error or 5xx might be a successful write whose response
        // was lost. Keep the immutable operation in memory until it is confirmed.
        if (e.network || !e.status || e.status >= 500) {
          action.uncertain = true;
          this.ghNotice = 'We could not confirm whether the action was saved. Retry the same action when connected; do not send a new reply.';
        } else {
          this.ghPending = null;
          this.ghNotice = e.message;
          if (e.code === 'conflict' || /while you had this open/.test(e.message)) {
            await this.ghFetchDetail(action.id, true);
            if (token === this.token) this.ghNotice = 'The conversation changed. Your draft is still here. Read the latest messages before trying again.';
          }
        }
      } finally { if (token === this.token) this.ghSending = false; }
    },
    async ghNewLink() {
      if (this.ghLocked() || this.busy) return;
      const ref = this.ghRef.trim(), token = this.token;
      if (!ref || !await this.confirmAsk('Replace the link of ' + ref.toUpperCase() + '?', { body: 'The link the guest has now stops working. A new one is sent to the phone or email on the booking.', yes: 'Replace the link' })) return;
      if (token !== this.token) return;
      const r = await this.run(() => this.api('POST', '/help/new-link', { ref }));
      if (!r || token !== this.token) return;
      this.ghRef = '';
      this.toast(r.told ? 'Done. ' + r.guest + ' gets the new link by message.' : 'Done, but we could not message ' + r.guest + '. They can get the new link from “Find my booking” on your page.');
    },
  };
}
