// The owner dashboard's Jobs tab (T137): the hotel's job adverts on
// ghms.ng/jobs, who applied, and people looking for work, with their phones.
// Kept apart from owner.js; see owner_page.js.
function ownerJobs() {
  return {
    jb: null, jbView: 'mine', jbForm: null, jbApps: null, jbAppsPage: 1, jbAppsFor: 0,
    jbPeople: null, jbPeoplePage: 1, jbReport: null, jbFind: { state: '', town: '', role: '' },
    async loadJobs() {
      this.jb = await this.api('GET', '/jobs');
      if (this.jbView === 'apps') await this.loadJobApps();
      if (this.jbView === 'people') await this.loadJobPeople();
    },
    jbNew() {
      const d = this.jb.defaults, last = new Date(Date.now() + this.jb.days * 864e5);
      this.jbForm = { id: 0, title: '', role: '', kind: 'full_time', state: d.state || '', town: d.town || '', area: d.area || '',
        pay_min: '', pay_max: '', details: '', phone: d.phone || '', closes_on: last.toISOString().slice(0, 10) };
    },
    jbEdit(x) {
      const j = x.job;
      this.jbForm = { id: j.id, title: j.title, role: j.role, kind: j.kind, state: j.state, town: j.town, area: j.area,
        pay_min: j.pay_min_kobo ? String(j.pay_min_kobo / 100) : '', pay_max: j.pay_max_kobo ? String(j.pay_max_kobo / 100) : '',
        details: j.details, phone: j.phone, closes_on: x.state === 'open' || x.state === 'checking' ? j.closes_on : new Date(Date.now() + this.jb.days * 864e5).toISOString().slice(0, 10) };
    },
    jbKobo(v) { const n = Math.round(parseFloat(String(v || '').replace(/[, ₦]/g, '')) * 100); return isFinite(n) && n > 0 ? n : 0; },
    async jbSave() {
      const f = this.jbForm;
      const body = { id: f.id, title: f.title, role: f.role, kind: f.kind, state: f.state, town: f.town, area: f.area, details: f.details, phone: f.phone,
        closes_on: f.closes_on, pay_min_kobo: this.jbKobo(f.pay_min), pay_max_kobo: this.jbKobo(f.pay_max) };
      this.busy = true;
      try {
        await this.api('POST', '/jobs', body);
        this.toast(f.id ? 'Job saved' : 'Job posted on ghms.ng/jobs');
        this.jbForm = null; await this.loadJobs();
      } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    // T152: paid, and only if the owner wants it. Posting stays free.
    async jbPromote(x) {
      const o = this.jb.offer;
      if (!confirm('Show “' + x.job.title + '” above other jobs for ' + o.days + ' days? It costs ' + o.price + ', once. You pay on Paystack’s page.')) return;
      this.busy = true;
      try { const r = await this.api('POST', '/jobs/' + x.job.id + '/promote', { amount_kobo: o.price_kobo }); window.location.href = r.url; } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async jbSendReport() {
      const f = this.jbReport;
      this.busy = true;
      try { await this.api('POST', '/jobs/people/' + f.id + '/report', { why: f.why, note: f.note }); this.jbReport = null; this.toast('Thank you. A person will look at it.'); } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async jbClose(x) {
      if (!confirm('Close “' + x.job.title + '”? It stops showing, and nobody else can apply.')) return;
      try { await this.api('POST', '/jobs/' + x.job.id + '/close', {}); this.toast('Job closed'); await this.loadJobs(); } catch (e) { this.toast(e.message, true); }
    },
    jbState(x) { return { open: 'Open', closed: 'Closed', ended: 'Ended', checking: 'Being checked', removed: 'Taken down by ghms.ng' }[x.state] || x.state; },
    async jbShowApps(job) { this.jbView = 'apps'; this.jbAppsFor = job || 0; this.jbAppsPage = 1; await this.loadJobApps(); },
    async loadJobApps() {
      const q = 'page=' + this.jbAppsPage + '&size=' + this.pageSize() + (this.jbAppsFor ? '&job=' + this.jbAppsFor : '');
      const d = await this.api('GET', '/jobs/applications?' + q);
      this.jbApps = { ...d, go: p => { this.jbAppsPage = p; this.loadJobApps(); } };
    },
    async jbSeen(a) {
      if (a.seen) return;
      try { await this.api('POST', '/jobs/applications/' + a.id + '/seen', {}); a.seen = new Date().toISOString(); this.loadStatus(); } catch (e) { this.toast(e.message, true); }
    },
    jbAppsTitle() {
      const x = this.jb && this.jb.jobs.find(x => x.job.id === this.jbAppsFor);
      return x ? 'Applications for ' + x.job.title : 'All applications';
    },
    async loadJobPeople() {
      const f = this.jbFind, q = new URLSearchParams({ page: this.jbPeoplePage, state: f.state, town: f.town, role: f.role });
      const d = await this.api('GET', '/jobs/people?' + q);
      this.jbPeople = { ...d, go: p => { this.jbPeoplePage = p; this.loadJobPeople(); } };
    },
    jbRole(k) { const r = this.jb && this.jb.roles.find(r => r[0] === k); return r ? r[1] : k; },
    jbTel(p) { return 'tel:' + String(p || '').replace(/\s/g, ''); },
    jbWa(p, name) { const n = String(p || '').replace(/\D/g, '').replace(/^0/, '234'); return 'https://wa.me/' + n + '?text=' + encodeURIComponent('Hello ' + name + ', we saw your post on ghms.ng about hotel work.'); },
  };
}
