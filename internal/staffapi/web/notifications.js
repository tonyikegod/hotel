// The bell (T27): in-app notifications for staff, checked every 15 seconds
// (no websockets). Each person sees what is for their role or for them, and
// marks or removes only their own. Kept apart from app.js; joined into the
// app with one line (...notificationsPage()) and started by the bell's
// x-init.
function notificationsPage() {
  return {
    bell: { open: false, unread: 0, items: [], top: 0 }, bellTimer: null,

    startBell() {
      clearInterval(this.bellTimer);
      this.loadBell();
      this.bellTimer = setInterval(() => this.loadBell(), 15000);
    },
    async loadBell() {
      if (!this.me || this.me.must_change_password) return;
      try { this.bellShow(await this.api('GET', '/notifications')); } catch (e) { /* offline or logged out: try again later */ }
    },
    bellShow(n) {
      this.bell.unread = n.unread; this.bell.items = n.items;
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
    async bellGo(n) {
      this.bell.open = false;
      if (!n.read) { try { this.bellShow(await this.api('POST', '/notifications/read', { ids: [n.id] })); } catch (e) { } }
      if (n.link) location.hash = n.link;
    },
    async bellReadAll() {
      const r = await this.run(() => this.api('POST', '/notifications/read', {}));
      if (r) this.bellShow(r);
    },
    async bellRemove(n) {
      const r = await this.run(() => this.api('DELETE', '/notifications/' + n.id));
      if (r) this.bellShow(r);
    },
    bellAgo(ts) {
      const m = Math.round((Date.now() - new Date(ts).getTime()) / 60000);
      if (m < 1) return 'just now';
      if (m < 60) return m + ' min ago';
      if (m < 24 * 60) return Math.round(m / 60) + ' h ago';
      return fmtTime(ts);
    },
  };
}
