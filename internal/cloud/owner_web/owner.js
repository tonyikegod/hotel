const naira = k => Number.isSafeInteger(k) ? '₦' + (k / 100).toLocaleString('en-NG', { maximumFractionDigits: 2 }) : 'Unavailable';
const fmtDate = s => s ? new Date(s + 'T00:00:00').toLocaleDateString('en-GB', { weekday: 'short', day: 'numeric', month: 'short' }) : '';
const fmtTime = s => s ? new Date(s).toLocaleString('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '';
// The month in Lagos as YYYY-MM: just after midnight on the 1st it is still
// last month in UTC.
const lagosMonth = () => new Intl.DateTimeFormat('en-CA', { timeZone: 'Africa/Lagos', year: 'numeric', month: '2-digit' }).format(new Date()).slice(0, 7);
const label = s => (s || '').replace(/_/g, ' ');
const METHODS = { cash: 'Cash', pos: 'POS / card', transfer: 'Bank transfer', paystack: 'Paystack (online)', other: 'Other' };

// The four tabs used every day, and the rest under More (T73).
const MAIN_TABS = [['overview', 'Overview'], ['bookings', 'Bookings'], ['transfers', 'Payments'], ['rooms', 'Rooms']];
const MORE_TABS = [['help', 'Guest help'], ['page', 'Booking page'], ['listing', 'Listing and reviews'], ['payments', 'Paystack payments'], ['shifts', 'Cash shifts'], ['activity', 'Staff activity'], ['alerts', 'Alerts'], ['settings', 'Settings'], ['billing', 'Subscription']];

// T128: the menu, grouped as in the sidebar; the first group is also the
// phone's tab bar.
const OWNER_NAV = [
  { sec: '', items: [['overview', 'Overview', 'home'], ['bookings', 'Bookings', 'calendar'], ['transfers', 'Payments', 'cash'], ['rooms', 'Rooms', 'bed']] },
  { sec: 'Guests', items: [['help', 'Guest help', 'help']] },
  { sec: 'Your page', items: [['page', 'Booking page', 'door'], ['listing', 'Listing and reviews', 'list'], ['jobs', 'Jobs', 'users']] },
  { sec: 'Money', items: [['payments', 'Paystack payments', 'money'], ['shifts', 'Cash shifts', 'receipt'], ['billing', 'Subscription', 'key']] },
  { sec: 'Team and settings', items: [['activity', 'Staff activity', 'users'], ['alerts', 'Alerts', 'bell'], ['settings', 'Settings', 'gear']] },
];

function owner() {
  return {
    MAIN_TABS, MORE_TABS, OWNER_NAV, inMore() { return MORE_TABS.some(t => t[0] === this.tab); },
    tabName() { for (const s of OWNER_NAV) for (const [k, v] of s.items) if (k === this.tab) return v; return 'Overview'; },
    navCount(k) { return !this.st ? 0 : k === 'transfers' ? (this.st.transfers_to_check || 0) : k === 'bookings' ? (this.st.cancels_to_check || 0) : k === 'jobs' ? (this.st.job_apps_new || 0) : k === 'help' ? (this.st.help_to_answer || 0) : 0; },
    energyDay: '', energyRows: null,
    async loadEnergy() {
      this.energyRows = null;
      const path = '/energy?day=' + encodeURIComponent(this.energyDay);
      try { this.energyRows = await this.api('GET', path); }
      catch (e) { this.toast(e.message, true); }
    },
    energyReading(e) {
      return [this.fmtTime(e.last), e.watts != null && e.watts.toFixed(1) + ' W',
        e.volts != null && e.volts.toFixed(1) + ' V', e.amps != null && e.amps.toFixed(3) + ' A'].filter(Boolean).join(' · ');
    },
    token: localStorage.getItem('hms_owner') || '', email: '', password: '', error: '',
    brand: { platform: '', hotel: '', logo: '' }, // T65: whose login this is
    viewRequest: 0, loadingView: false, viewKeys: {},
    ov: null, st: null, stErr: '', stAt: '', tabErr: '', tabAt: {}, tab: 'overview', month: '', today: null, report: null, bookings: [], board: [], payments: [], audit: [], shifts: [],
    code: '', sub: '', chat: '', busy: false, toasts: [],
    naira, fmtDate, fmtTime, label, method: m => METHODS[m] || label(m),
    ...pagerPage(), // the staff app's pager.js: page numbers for every list
    ...ownerPage(), // owner_page.js: the Booking page tab
    ...ownerAlerts(), // owner_alerts.js: the Alerts tab
    ...ownerReports(), // owner_reports.js: daily and weekly emails, on the Alerts tab
    ...ownerTransfers(), // owner_transfers.js: the Bank transfers tab
    ...ownerHelp(), // owner_help.js: guests' requests for help (T188)
    ...ownerJobs(), // owner_jobs.js: the Jobs tab (T137)
    ...ownerBilling(), // owner_billing.js: the Subscription tab

    async init() {
      const target = new URLSearchParams(location.search).get('desk');
      if (OWNER_NAV.some(group => group.items.some(([key]) => key === target))) {
        this.tab = target;
        history.replaceState(null, '', location.pathname);
      }
      fetch('/owner/api/brand').then(r => r.json()).then(b => { this.brand = b; if (b.hotel) document.title = b.hotel + ' · Owner'; }).catch(() => {});
      if (this.token) await this.refresh(); setInterval(() => this.token && this.loadStatus(), 20000);
    },
    async api(method, path, body) {
      const session = this.token;
      const res = await fetch('/owner/api' + path, { method, headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + this.token }, body: body ? JSON.stringify(body) : undefined });
      const data = await res.json().catch(() => undefined);
      if (session !== this.token) throw new Error('Session changed');
      if (data === undefined && res.ok && res.status !== 204) throw new Error('Incomplete reply. Try again.');
      if (res.status === 401 && path !== '/login') { this.logout(); throw new Error('Please log in again'); }
      if (!res.ok) throw new Error(data?.error || (res.status >= 500 ? 'ghms.ng had a problem (' + res.status + '). Try again in a minute' : 'Error ' + res.status));
      return data;
    },
    toast(msg, bad) { const t = { id: Math.random(), msg, bad }; this.toasts.push(t); setTimeout(() => this.toasts = this.toasts.filter(x => x.id !== t.id), 4000); },
    async downloadHotel() {
      this.busy=true;
      try {
        const target=window.showSaveFilePicker ? await window.showSaveFilePicker({suggestedName:'hotel.zip'}) : null;
        const response=await fetch('/owner/api'+'/export.zip',{headers:{Authorization:'Bearer '+this.token}});
        if (!response.ok) throw new Error();
        if (target) await response.body.pipeTo(await target.createWritable());
        else {
          const a=document.createElement('a');
          a.href=URL.createObjectURL(await response.blob());
          a.download='hotel.zip'; a.click(); setTimeout(()=>URL.revokeObjectURL(a.href),60000);
        }
      } catch (e) { if(e.name!=='AbortError') this.toast('Download failed. Check your connection and access.',true); }
      finally { this.busy=false; }
    },
    async login() {
      this.error = '';
      try { const r = await this.api('POST', '/login', { email: this.email, password: this.password }); this.token = r.token; localStorage.setItem('hms_owner', r.token); this.password = ''; await this.refresh(); }
      catch (e) { this.error = e.message; }
    },
    // T130: the owner's own password; the answer is a new token, as every
    // other session ends.
    async changeOwnPassword(current, next) {
      const r = await this.api('POST', '/password', { current, new: next });
      this.token = r.token; localStorage.setItem('hms_owner', r.token);
      this.toast('Password changed. Other phones and computers are signed out.');
      return true;
    },
    logout() {
      localStorage.removeItem('hms_owner');
      // Invalidate pending replies and clear the previous hotel's loaded views.
      const next = this.viewRequest + 1;
      Object.assign(this, owner(), { viewRequest: next });
    },
    notices: [],
    // News from ghms.ng. Closing one hides it on this device only.
    async loadNotices() {
      let gone = []; try { gone = JSON.parse(localStorage.getItem('hms_notices') || '[]'); } catch (e) { /* show them all */ }
      try { this.notices = (await this.api('GET', '/notices')).filter(n => !gone.includes(n.id)); } catch (e) { /* only news */ }
    },
    closeNotice(n) {
      this.notices = this.notices.filter(x => x.id !== n.id);
      try { localStorage.setItem('hms_notices', JSON.stringify([...JSON.parse(localStorage.getItem('hms_notices') || '[]'), n.id].slice(-50))); } catch (e) { /* it comes back next time */ }
    },
    // When ghms.ng can't be reached the owner is told so, with the time the
    // figures were last right. It is never shown as "logged out" or as the
    // hotel being online (T92).
    async loadStatus() {
      const session = this.token;
      try {
        const status = await this.api('GET', '/status');
        if (this.token !== session) return;
        if (!status?.tenant) throw new Error('Incomplete hotel status');
        this.st = status;
        this.stErr = ''; this.stAt = new Date().toISOString();
        this.sub = this.sub || this.st.tenant.paystack_subaccount;
        this.chat = this.chat || this.st.tenant.telegram_chat_id;
      } catch (e) { if (this.token !== session) return; this.stErr = this.token ? (e instanceof TypeError ? 'No connection to ghms.ng' : e.message) : ''; }
    },
    tgCode: '', tgReports: null,
    async telegramReports(action) {
      this.busy = true;
      try {
        const body = action ? {action, code: this.tgCode.trim(), daily: !!this.tgReports?.daily, weekly: !!this.tgReports?.weekly} : undefined;
        this.tgReports = await this.api(action ? 'POST' : 'GET', '/telegram-reports', body);
        this.tgCode = '';
        if (action) this.toast(action === 'unlink' ? 'Reports disconnected' : action === 'link' ? 'Private chat linked' : 'Report schedule saved');
      } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async testTelegram() {
      this.busy = true;
      try { await this.api('POST', '/telegram-test'); this.toast('Test message sent. Check Telegram.'); }
      catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async refresh() {
      await this.loadStatus();
      if (!this.st) return;
      this.loadNotices();
      this.billingReturn();
      if (location.hash === '#billing') this.tab = 'billing';
      if (!this.month) this.month = lagosMonth(); // the hotel's month, not London's
      await this.show(this.tab);
    },
    range() {
      const from = this.month + '-01';
      const d = new Date(from + 'T00:00:00Z'); d.setUTCMonth(d.getUTCMonth() + 1);
      return 'from=' + from + '&to=' + d.toISOString().slice(0, 10);
    },
    calendarData:{rooms:[],feeds:[]}, calendarRoom:'', calendarChannel:'Booking.com', calendarURL:'', calendarLink:'',
    async calendarChange(action) {
      if (!this.calendarRoom) return this.toast('Choose a room first.',true);
      if (action==='rotate' && !confirm('Create a new private link? Any previous link for this room will stop working.')) return;
      if (action==='remove' && !confirm('Release this site’s blocks on the next successful sync?')) return;
      this.busy=true;
      try {
        const result=await this.api('POST','/calendars',{room_id:Number(this.calendarRoom),channel:this.calendarChannel,url:action==='save'?this.calendarURL:'',rotate:action==='rotate',remove:action==='remove'});
        this.calendarURL=''; this.calendarLink=result.link||'';
        this.calendarData=await this.api('GET','/calendars');
        if (!result.link) this.toast('Saved for the next calendar check.');
      } catch(e){this.toast(e.message,true);} finally {this.busy=false;}
    },
    async show(tab) {
      if (this.unpaid()) tab = 'billing'; // the rest of the dashboard is closed until the bill is paid
      this.tab = tab;
      const request = ++this.viewRequest;
      const current = () => this.viewRequest === request && this.tab === tab;
      this.tabErr = '';
      this.loadingView = true;
      const key = ['overview', 'bookings', 'shifts'].includes(tab) ? this.month + (tab === 'bookings' ? '/' + this.bkPage : '') : tab;
      if (this.viewKeys[tab] !== key) {
        delete this.tabAt[tab];
        if (tab === 'overview') this.ov = this.report = this.today = null;
      }
      const names = { overview: "today's figures", bookings: 'bookings', rooms: 'rooms', transfers: 'payments', payments: 'online payments', activity: 'staff activity', shifts: 'cash shifts', billing: 'your subscription', alerts: 'alerts', settings: 'settings', jobs: 'jobs', help: 'guest help' };
      try {
        if (tab === 'settings') {
          this.calendarLink = '';
          await this.telegramReports();
          this.calendarData = await this.api('GET', '/calendars');
        }
        if (tab === 'billing') await this.loadBilling();
        if (tab === 'overview') {
          const [today, report, ov] = await Promise.all([this.api('GET', '/today'), this.api('GET', '/report?' + this.range()), this.api('GET', '/overview?month=' + this.month)]);
          if (!current()) return;
          if (ov?.month !== this.month || !Number.isSafeInteger(ov.today_figures?.received_kobo) ||
              !Number.isSafeInteger(ov.today_figures?.earned_kobo) || !Number.isSafeInteger(ov.owing?.kobo) ||
              !Number.isFinite(ov.period?.occupancy_pct) || !ov.before || !Number.isFinite(report?.occupancy_pct) ||
              !Number.isInteger(today?.in_house) || !Array.isArray(today.arrivals) || !Array.isArray(today.departures)) {
            throw new Error('Incomplete hotel figures');
          }
          [this.today, this.report, this.ov] = [today, report, ov];
        }
        if (tab === 'bookings') await this.loadOwnerBookings(current);
        if (tab === 'rooms') {
          const rooms = await this.api('GET', '/board');
          if (current()) this.board = rooms;
        }
        if (tab === 'transfers') await this.loadTransfers();
        if (tab === 'jobs') await this.loadJobs();
        if (tab === 'payments' || tab === 'shifts') {
          const rows = await this.api('GET', tab === 'payments' ? '/payments' : '/shifts?' + this.range());
          if (!current()) return;
          // ListShifts encodes an empty slice as null.
          if (!Array.isArray(rows) && !(tab === 'shifts' && rows === null)) throw new Error('Incomplete list');
          this[tab] = rows || [];
        }
        if (tab === 'activity') await this.loadOwnerAudit(current);
        if (tab === 'help') await this.loadHelp(current);
        if (tab === 'alerts') await Promise.all([this.loadAlerts(), this.loadReports()]);
        if (current()) { this.tabErr = ''; this.viewKeys[tab] = key; this.tabAt[tab] = new Date().toISOString(); }
      } catch (e) {
        if (!current()) return;
        const at = this.tabAt[tab], why = e instanceof TypeError ? 'No connection to ghms.ng.' : e.message + '.';
        this.tabErr = 'Could not load ' + (names[tab] || 'this page') + '. ' + why + (at ? ' Showing the last update from ' + fmtTime(at) + '.' : ' No figures are available yet.');
      } finally {
        if (current()) this.loadingView = false;
      }
    },
    // Bookings and staff activity come a page at a time from the server, so
    // every record can be reached (T95): the activity list used to stop at
    // the newest 300 and bookings at 1,000 a month.
    bkFar: null, bkPage: 1, auditFar: null, auditPage: 1,
    async loadOwnerBookings(current) {
      const [pg, asks] = await Promise.all([
        this.api('GET', '/bookings?' + this.range() + '&page=' + this.bkPage + '&size=' + this.pageSize()),
        this.api('GET', '/cancel-requests'),
      ]);
      if (!current()) return;
      if (!Array.isArray(pg?.items) || !Array.isArray(asks)) throw new Error('Incomplete bookings');
      this.asks = asks;
      this.bookings = pg.items;
      this.bkFar = { page: pg.page, total: pg.total, size: pg.size, go: p => { this.bkPage = p; this.show('bookings'); } };
    },
    async loadOwnerAudit(current) {
      const pg = await this.api('GET', '/audit?page=' + this.auditPage + '&size=' + this.pageSize());
      if (!current()) return;
      this.audit = pg.items;
      this.auditFar = { page: pg.page, total: pg.total, size: pg.size, go: p => { this.auditPage = p; this.show('activity'); } };
    },
    // Overview (T96): how a figure compares with the same days last month.
    delta(cur, prev, lowerIsBetter) {
      if (cur == null || prev == null) return { text: '', cls: '' };
      if (!prev) return cur ? { text: 'none last month', cls: '' } : { text: 'same as last month', cls: '' };
      const pct = Math.round(100 * (cur - prev) / Math.abs(prev));
      if (pct === 0) return { text: 'same as last month', cls: '' };
      const good = lowerIsBetter ? pct < 0 : pct > 0;
      return { text: (pct > 0 ? '▲ ' : '▼ ') + Math.abs(pct) + '% on last month', cls: good ? 'up' : 'down' };
    },
    ovRange() {
      const o = this.ov; if (!o) return '';
      const last = new Date(o.period.to + 'T00:00:00Z'); last.setUTCDate(last.getUTCDate() - 1); // dates, not moments: no time zone
      return fmtDate(o.period.from) + ' to ' + fmtDate(last.toISOString().slice(0, 10)) + ', compared with the same ' + o.days + ' days of last month';
    },
    // Things the owner should look at, each from the records, with where to look.
    ovAlerts() {
      const o = this.ov, s = this.st, out = []; if (!o) return out;
      const n = (k, one, many) => k + ' ' + (k === 1 ? one : many);
      if (o.short_shifts) out.push({ cls: 'bad', text: n(o.short_shifts, 'cash shift was', 'cash shifts were') + ' short this month, ' + naira(o.short_kobo) + ' in all.', tab: 'shifts', link: 'See shifts' });
      if (o.left_owing) out.push({ cls: 'bad', text: n(o.left_owing, 'guest', 'guests') + ' left owing ' + naira(o.left_owing_kobo) + ' in the last 60 days.', tab: 'bookings', link: 'See bookings' });
      if (o.urgent_faults) out.push({ cls: 'bad', text: n(o.urgent_faults, 'urgent repair is', 'urgent repairs are') + ' open.' });
      if (o.out_of_order) out.push({ cls: 'warn', text: n(o.out_of_order, 'room is', 'rooms are') + ' out of order and can’t be sold.', tab: 'rooms', link: 'See rooms' });
      if (o.open_shifts) out.push({ cls: 'info', text: n(o.open_shifts, 'cash shift is', 'cash shifts are') + ' still open.', tab: 'shifts', link: 'See shifts' });
      if (s && s.unreached && s.unreached.length) out.push({ cls: 'bad', text: 'No SMS or email could reach the guest of ' + (s.unreached.length === 1 ? 'booking ' : 'bookings ') + s.unreached.slice(0, 3).join(', ') + (s.unreached.length > 3 ? ' and ' + (s.unreached.length - 3) + ' more' : '') + '. Please call them.', tab: 'bookings', link: 'See bookings' });
      if (s && s.tenant.mode === 'edge' && !s.online) out.push({ cls: 'warn', text: 'The hotel computer is offline, so these figures stop at the last time it was online and guests can’t book online.' });
      return out;
    },
    pill() {
      const s = this.st; if (!s) return { cls: '', text: '' };
      if (this.stErr) return { cls: 'bad', text: "Can't reach ghms.ng" + (this.stAt ? ' · status from ' + fmtTime(this.stAt) : '') };
      if (s.tenant.mode === 'cloud') return { cls: 'ok', text: 'Cloud hotel · online' };
      if (s.online) return { cls: 'ok', text: 'Hotel system online' };
      return { cls: 'bad', text: s.last_seen ? 'Hotel system offline since ' + fmtTime(s.last_seen) : 'Hotel system not connected yet' };
    },
    refunds() { return this.payments.filter(p => p.status === 'refund_needed' && p.refunded_kobo < p.amount_kobo); },
    async save(body, msg) {
      this.busy = true;
      try { await this.api('POST', '/settings', body); this.toast(msg); await this.loadStatus(); }
      catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    // T240: the hotel's own computer.
    onWindows: /Windows NT/.test(navigator.userAgent),
    fileMB(n) { return Math.max(1, Math.round(n / 1e6)) + ' MB'; },
    async sendSetup() {
      const url = this.st.setup.url;
      try {
        if (navigator.share) return await navigator.share({ title: 'GHMS setup for Windows', url });
        await navigator.clipboard.writeText(url);
        this.toast('Link copied. Paste it in a message to that computer.');
      } catch (e) { if (e.name !== 'AbortError') this.toast('Type this address on that computer: ' + url.replace(/^https?:\/\//, ''), true); }
    },
    async toComputer() {
      await this.show('settings');
      this.$nextTick(() => { const d = document.getElementById('pc-setup'); if (d) { d.open = true; d.scrollIntoView({ block: 'start' }); } });
    },
    async newCode() {
      try { this.code = (await this.api('POST', '/pairing-code')).code; } catch (e) { this.toast(e.message, true); }
    },
  };
}

// Big amounts stay on one line: a figure too wide for its card is made a
// little smaller instead of breaking ("₦246,70" over "0" on a phone).
(() => {
  const fit = () => document.querySelectorAll('.stat .v').forEach(v => {
    v.style.fontSize = '';
    let size = parseFloat(getComputedStyle(v).fontSize);
    while (v.scrollWidth > v.clientWidth + 1 && size > 14) { size -= 1; v.style.fontSize = size + 'px'; }
  });
  let frame = 0;
  const soon = () => { cancelAnimationFrame(frame); frame = requestAnimationFrame(fit); };
  new MutationObserver(soon).observe(document.body, { childList: true, characterData: true, subtree: true });
  addEventListener('resize', soon);
  soon();
})();
