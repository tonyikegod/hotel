// The bell (T27): in-app notifications for staff, checked every 15 seconds
// (no websockets) while the app is on the screen, and at once when somebody
// comes back to it. Each person sees what is for their role or for them, and
// marks or removes only their own. Kept apart from app.js; joined into the
// app with one line (...notificationsPage()) and started by the bell's
// x-init.
function notificationsPage() {
  return {
    bell: { open: false, unread: 0, items: [], top: 0 }, bellTimer: null, bellWatch: false,
    bellSession: '', bellEpoch: 0, bellLoadID: 0, bellLoading: false, bellMutating: false, bellError: '', bellChecked: 0,

    startBell() {
      clearInterval(this.bellTimer);
      if (!this.bellWatch) {
        this.bellWatch = true;
        document.addEventListener('visibilitychange', () => { if (!document.hidden) this.loadBell(); });
      }
      if (this.bellSession !== this.token) {
        this.bellSession = this.token; this.bellEpoch++; this.bellLoadID++;
        this.bell = { open: false, unread: 0, items: [], top: 0 };
        this.bellLoading = false; this.bellMutating = false; this.bellChecked = 0; this.bellError = '';
      }
      this.loadBell();
      this.bellTimer = setInterval(() => { if (!document.hidden) this.loadBell(); }, 15000);
    },
    async loadBell() {
      if (!this.me || this.me.must_change_password || this.bellSession !== this.token || this.bellLoading || this.bellMutating) return;
      const token = this.token, epoch = this.bellEpoch, id = ++this.bellLoadID;
      this.bellLoading = true;
      try {
        const n = await this.api('GET', '/notifications');
        // A read/remove action may have completed after this poll started.
        // Never put its older unread count back over the confirmed change.
        if (token === this.token && epoch === this.bellEpoch) this.bellShow(n);
      } catch (e) {
        if (token === this.token && epoch === this.bellEpoch) this.bellError = this.bellChecked ? 'Could not refresh notifications. The last known list is shown.' : 'Notifications could not load. Try refresh.';
      } finally { if (token === this.token && id === this.bellLoadID) this.bellLoading = false; }
    },
    bellShow(n) {
      this.bell.unread = n.unread; this.bell.items = n.items || [];
      this.bellError = ''; this.bellChecked = Date.now();
      const base = (this.hotel || 'HMS') + ' · HMS';
      document.title = n.unread ? '(' + n.unread + ') ' + base : base;
    },
    toggleBell(ev) {
      this.bell.open = !this.bell.open;
      if (this.bell.open) { this.bell.top = ev.currentTarget.getBoundingClientRect().bottom + 6; this.loadBell(); }
    },
    // On a phone the bell isn't at the screen's edge, so the panel spans the
    // screen just under it instead of hanging off one side.
    bellStyle() { return window.innerWidth < 700 ? `position:fixed;left:14px;right:14px;width:auto;max-width:none;top:${this.bell.top}px` : ''; },
    bellGo(n) {
      this.bell.open = false;
      // Navigation must not wait on a slow notification-marking connection.
      if (n.link) location.hash = n.link;
      if (!n.read) return this.bellMutate('POST', '/notifications/read', { ids: [n.id] });
    },
    async bellMutate(method, path, body) {
      if (!this.me || this.bellSession !== this.token || this.bellMutating) return;
      const token = this.token, epoch = ++this.bellEpoch;
      this.bellMutating = true;
      try {
        const n = await this.api(method, path, body);
        if (token === this.token && epoch === this.bellEpoch) this.bellShow(n);
      } catch (e) {
        if (token === this.token && epoch === this.bellEpoch) {
          this.bellError = 'The notification change could not be confirmed. Refresh to check its current state.';
          this.toast(this.bellError, true);
        }
      } finally { if (token === this.token && epoch === this.bellEpoch) this.bellMutating = false; }
    },
    // Only those on the screen and older: one that arrives meanwhile stays unread.
    bellReadAll() { return this.bellMutate('POST', '/notifications/read', { up_to: this.bell.items.length ? this.bell.items[0].id : 0 }); },
    bellRemove(n) { return this.bellMutate('DELETE', '/notifications/' + n.id); },
    bellAgo(ts) {
      const m = Math.round((Date.now() - new Date(ts).getTime()) / 60000);
      if (m < 1) return 'just now';
      if (m < 60) return m + ' min ago';
      if (m < 24 * 60) return Math.round(m / 60) + ' h ago';
      return fmtTime(ts);
    },
  };
}
