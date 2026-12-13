const naira = k => '₦' + ((k || 0) / 100).toLocaleString('en-NG', { maximumFractionDigits: 0 });
const fmtTime = s => s ? new Date(s).toLocaleString('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '';
const label = s => (s || '').replace(/_/g, ' ');
const PAYSTACK = { ready: 'Ready', no_subaccount: 'No subaccount', off: 'Off' };
const BILL = { trial: ['Trial', 'online'], active: ['Paid', 'checked_in'], past_due: ['Payment due', 'hold'], suspended: ['Unpaid, suspended', 'cancelled'] };
const toKobo = n => Math.round(Number(n || 0) * 100);

function admin() {
  return {
    // The token lives in sessionStorage: it is gone when the tab closes.
    token: sessionStorage.getItem('hms_admin') || '', me: null, email: '', password: '', error: '',
    drafts: [],
    tab: 'hotels', totals: null, list: { hotels: [], total: 0, page: 1, pages: 1 },
    q: '', filter: 'all', page: 1, sel: null, audit: null, adminAudit: [], secret: null,
    suspendFor: null, reason: '', busy: false, toasts: [],
    prices: null, billing: null, extendDays: 7, extendReason: '',
    naira, fmtTime, label, paystack: p => PAYSTACK[p] || p,

    async init() { if (this.token) await this.refresh(); },
    async api(method, path, body) {
      const res = await fetch('/admin/api' + path, { method, headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + this.token }, body: body ? JSON.stringify(body) : undefined });
      const data = await res.json().catch(() => ({}));
      if (res.status === 401 && path !== '/login') { this.logout(); throw new Error('Please log in again'); }
      if (!res.ok) throw new Error(data.error || 'Error ' + res.status);
      return data;
    },
    toast(msg, bad) { const t = { id: Math.random(), msg, bad }; this.toasts.push(t); setTimeout(() => this.toasts = this.toasts.filter(x => x.id !== t.id), 5000); },
    async login() {
      this.error = '';
      try { const r = await this.api('POST', '/login', { email: this.email, password: this.password }); this.token = r.token; sessionStorage.setItem('hms_admin', r.token); this.password = ''; await this.refresh(); }
      catch (e) { this.error = e.message; }
    },
    logout() { this.token = ''; this.me = null; this.secret = null; sessionStorage.removeItem('hms_admin'); },
    async refresh(fresh) {
      try {
        this.me = await this.api('GET', '/me');
        const f = fresh ? '?fresh=1' : '';
        this.totals = await this.api('GET', '/totals' + f);
        await this.loadHotels();
      } catch (e) { this.toast(e.message, true); }
    },
    async loadHotels() {
      const p = new URLSearchParams({ q: this.q, filter: this.filter, page: this.page });
      try { this.list = await this.api('GET', '/hotels?' + p); this.page = this.list.page; } catch (e) { this.toast(e.message, true); }
    },
    search() { this.page = 1; this.loadHotels(); },
    go(p) { this.page = p; this.loadHotels(); },
    seen(h) {
      if (h.mode === 'cloud') return { cls: 'ok', text: 'Cloud-only' };
      if (h.online) return { cls: 'ok', text: 'Online' };
      if (!h.last_seen) return { cls: 'bad', text: 'Never connected' };
      return { cls: h.offline_long ? 'bad' : 'warn', text: 'Offline since ' + fmtTime(h.last_seen) };
    },
    bill(s) { return BILL[s] || [s, '']; },
    async loadPrices() {
      try { const p = await this.api('GET', '/billing/settings'); this.prices = { price: p.price_per_room_kobo / 100, minimum: p.minimum_kobo / 100, trial: p.trial_days, grace: p.grace_days, updated: p.updated_at }; }
      catch (e) { this.toast(e.message, true); }
    },
    async savePrices() {
      this.busy = true;
      try {
        await this.api('POST', '/billing/settings', { price_per_room_kobo: toKobo(this.prices.price), minimum_kobo: toKobo(this.prices.minimum), trial_days: Number(this.prices.trial), grace_days: Number(this.prices.grace) });
        this.toast('Prices saved. They apply from each hotel\'s next bill.'); await this.loadPrices();
      } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async loadBilling(h) { try { this.billing = await this.api('GET', '/hotels/' + h.id + '/billing'); } catch (e) { this.toast(e.message, true); } },
    async extend(h) {
      this.busy = true;
      try {
        const r = await this.api('POST', '/hotels/' + h.id + '/billing/extend', { days: Number(this.extendDays), reason: this.extendReason });
        this.toast(h.name + ': now due ' + r.due_date); this.extendReason = '';
        await this.refresh(); await this.loadBilling(h);
        this.sel = this.list.hotels.find(x => x.id === h.id) || this.sel;
      } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async open(h) {
      this.sel = h; this.audit = null; this.secret = null; this.billing = null;
      this.loadBilling(h);
      try { this.audit = await this.api('GET', '/hotels/' + h.id + '/audit'); } catch (e) { this.toast(e.message, true); }
    },
    startSuspend(h) { this.suspendFor = h; this.reason = ''; },
    async suspend(h, on) {
      this.busy = true;
      try {
        await this.api('POST', '/hotels/' + h.id + '/suspend', { suspended: on, reason: on ? this.reason : '' });
        this.toast(on ? h.name + ': online booking suspended' : h.name + ': online booking restored');
        this.suspendFor = null; await this.refresh();
        if (this.sel && this.sel.id === h.id) this.sel = this.list.hotels.find(x => x.id === h.id) || this.sel;
      } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async resetOwner(h) {
      if (!confirmReset(h)) return;
      try { const r = await this.api('POST', '/hotels/' + h.id + '/reset-owner'); this.secret = { title: 'New owner password for ' + h.name, lines: ['Email: ' + r.email, 'Password: ' + r.password], note: 'Shown once. Read it to the owner by phone; it is not stored anywhere you can see again.' }; }
      catch (e) { this.toast(e.message, true); }
    },
    async pairingCode(h) {
      try { const r = await this.api('POST', '/hotels/' + h.id + '/pairing-code'); this.secret = { title: 'Pairing code for ' + h.name, lines: [r.code], note: 'Valid for ' + r.expires_in_hours + ' hours. The current hotel PC keeps working until the code is used on the new one.' }; }
      catch (e) { this.toast(e.message, true); }
    },
    // Changes made to the hotel; looking at its log is in Admin activity.
    actions() { return this.audit ? this.audit.admin.filter(e => e.action !== 'view_audit') : []; },
    async loadAdminAudit() { try { this.adminAudit = await this.api('GET', '/audit'); } catch (e) { this.toast(e.message, true); } },
  };
}
// A plain-JS check outside Alpine: resetting a password locks the owner out
// until they get the new one, so ask first.
function confirmReset(h) { return window.confirm('Give ' + h.name + "'s owner a new password? Their old password stops working at once."); }
