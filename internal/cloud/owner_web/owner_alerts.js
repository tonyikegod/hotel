// The owner dashboard's Alerts tab (T29): switches, quiet hours, and test
// messages (from T25). Kept apart from owner.js; see owner_page.js.
function ownerAlerts() {
  return {
    al: null, alOn: {}, quietFrom: '', quietTo: '',
    async loadAlerts() {
      try {
        this.al = await this.api('GET', '/alerts');
        this.alOn = Object.fromEntries(this.al.kinds.map(k => [k.key, k.on]));
        this.quietFrom = this.al.quiet_from; this.quietTo = this.al.quiet_to;
      } catch (e) { this.toast(e.message, true); }
    },
    async saveAlerts() {
      this.busy = true;
      try {
        // Only send what differs from each alert's default.
        const switches = {};
        for (const k of this.al.kinds) if (this.alOn[k.key] !== k.default_on) switches[k.key] = this.alOn[k.key];
        await this.api('POST', '/alerts', { switches, quiet_from: this.quietFrom, quiet_to: this.quietTo });
        this.toast('Alert settings saved'); await this.loadAlerts();
      } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async testMessage(kind) {
      this.busy = true;
      const path = { telegram: '/telegram-test', email: '/test-email', sms: '/test-sms' }[kind];
      try { const r = await this.api('POST', path); this.toast('Test message sent' + (r.to ? ' to ' + r.to : '') + '. Check it arrived.'); }
      catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
  };
}
