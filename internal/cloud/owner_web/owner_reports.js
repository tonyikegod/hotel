// The owner dashboard's email reports card on the Alerts tab (T30): daily
// report and weekly digest switches, the send time, and a test send. Kept
// apart from owner.js; see owner_page.js.
function ownerReports() {
  return {
    rep: null, repDaily: true, repWeekly: true, repAt: '07:00',
    showReports(r) {
      this.rep = r;
      this.repDaily = r.prefs.daily_on; this.repWeekly = r.prefs.weekly_on; this.repAt = r.prefs.send_at;
    },
    async loadReports() {
      try { this.showReports(await this.api('GET', '/reports')); }
      catch (e) { this.toast(e.message, true); }
    },
    async saveReports() {
      this.busy = true;
      try {
        this.showReports(await this.api('POST', '/reports', { daily_on: this.repDaily, weekly_on: this.repWeekly, send_at: this.repAt }));
        this.toast('Email report settings saved');
      } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async testReport() {
      this.busy = true;
      try { const r = await this.api('POST', '/reports/test'); this.toast("Today's report sent to " + r.to + '. Check it arrived.'); }
      catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
  };
}
