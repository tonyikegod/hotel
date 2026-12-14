const naira = k => '₦' + ((k || 0) / 100).toLocaleString('en-NG', { maximumFractionDigits: 0 });
const fmtDate = s => s ? new Date(s + 'T00:00:00').toLocaleDateString('en-GB', { weekday: 'short', day: 'numeric', month: 'short' }) : '';
const fmtTime = s => s ? new Date(s).toLocaleString('en-GB', { day: 'numeric', month: 'short', timeZone:'Africa/Lagos', hour12:true, hour:'numeric', minute: '2-digit' }) : '';
const label = s => (s || '').replace(/_/g, ' ');
const METHODS = { cash: 'Cash', pos: 'POS / card', transfer: 'Bank transfer', kora:'Kora',monnify:'Monnify',opay:'OPay',flutterwave:'Flutterwave',paystack: 'Paystack (online)', other: 'Other' };

function owner() {
  return {
    sections: [
      ['overview','Overview','home'], ['bookings','Bookings','calendar'], ['rooms','Rooms','rooms'],
      ['payments','Online payments','money'], ['activity','Staff activity','users'], ['shifts','Cash shifts','cash'],
      ['page','Booking page','list'], ['settings','Settings','gear'], ['alerts','Alerts','bell'], ['billing','Subscription','receipt']
    ],
    theme: localStorage.getItem('hms_theme') || (matchMedia('(prefers-color-scheme:dark)').matches?'dark':'light'),
    swapTheme() {
      this.theme = this.theme === 'light' ? 'dark' : 'light';
      document.documentElement.dataset.theme = this.theme;
      localStorage.setItem('hms_theme',this.theme);
    },
    more:false, page:1,
    visible(rows) { return rows.slice((this.page-1)*20,this.page*20); },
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
    st: null, tab: 'overview', month: '', today: null, report: null, bookings: [], board: [], payments: [], audit: [], shifts: [],
    code: '', chat: '', busy: false, toasts: [],
    naira, fmtDate, fmtTime, label, method: m => METHODS[m] || label(m),
    ...ownerPage(), // owner_page.js: the Booking page tab
    ...ownerAlerts(), // owner_alerts.js: the Alerts tab
    ...ownerReports(), // owner_reports.js: daily and weekly emails, on the Alerts tab
    ...ownerBilling(), // owner_billing.js: the Subscription tab

    gateways: {paystack:'Paystack',flutterwave:'Flutterwave',kora:'Kora',opay:'OPay',monnify:'Moniepoint (Monnify)'},
    async connectGateway(data) {
      this.busy=true;
      try {
        await this.api('POST','/gateway',data);
        this.st.gateway=data.disable?'':data.provider;
        await this.loadStatus();
        this.toast(data.disable?'Online checkout paused':'Account saved for new bookings');
        return true;
      } catch(e) { this.toast(e.message,true);return false; }
      finally { this.busy=false; }
    },
    async recheck(payment) {
      this.busy=true;
      try {
        await this.api('POST','/payments/'+encodeURIComponent(payment.reference)+'/verify');
        this.payments=await this.api('GET','/payments');
        this.toast('Payment status refreshed');
      } catch(e){this.toast(e.message,true);} finally {this.busy=false;}
    },
    async init() { document.documentElement.dataset.theme=this.theme; if (this.token) await this.refresh(); setInterval(() => this.token && this.loadStatus(), 20000); },
    async api(method, path, body) {
      const res = await fetch('/owner/api' + path, { method, headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + this.token }, body: body ? JSON.stringify(body) : undefined });
      const data = await res.json().catch(() => ({}));
      if (res.status === 401 && path !== '/login') { this.logout(); throw new Error('Please log in again'); }
      if (!res.ok) throw new Error(data.error || 'Error ' + res.status);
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
    logout() { this.token = ''; this.st = null; localStorage.removeItem('hms_owner'); },
    async loadStatus() {
      try {
        this.st = await this.api('GET', '/status');

        this.chat = this.chat || this.st.tenant.telegram_chat_id;
      } catch (e) { }
    },
    async testTelegram() {
      this.busy = true;
      try { await this.api('POST', '/telegram-test'); this.toast('Test message sent. Check Telegram.'); }
      catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async refresh() {
      await this.loadStatus();
      if (!this.st) return;
      this.billingReturn();
      if (location.hash === '#billing') this.tab = 'billing';
      if (!this.month) this.month = new Date().toISOString().slice(0, 7);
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
      this.more = false;
      this.page = 1;
      if (tab !== this.tab) window.scrollTo(0,0);
      this.tab = tab;
      try {
        if (tab==='settings') {this.calendarLink='';this.calendarData=await this.api('GET','/calendars');}
        if (tab === 'billing') await this.loadBilling();
        if (tab === 'overview') { [this.today, this.report] = await Promise.all([this.api('GET', '/today'), this.api('GET', '/report?' + this.range())]); }
        if (tab === 'bookings') this.bookings = await this.api('GET', '/bookings?' + this.range());
        if (tab === 'rooms') this.board = await this.api('GET', '/board');
        if (tab === 'payments') this.payments = await this.api('GET', '/payments');
        if (tab === 'activity') this.audit = await this.api('GET', '/audit');
        if (tab === 'shifts') this.shifts = await this.api('GET', '/shifts?' + this.range());
        if (tab === 'alerts') await Promise.all([this.loadAlerts(), this.loadReports()]);
      } catch (e) { this.toast(e.message, true); }
    },
    pill() {
      const s = this.st; if (!s) return { cls: '', text: '' };
      if (s.tenant.mode === 'cloud') return { cls: 'ok', text: 'Cloud hotel · online' };
      if (s.online) return { cls: 'ok', text: 'Hotel system online' };
      return { cls: 'bad', text: s.last_seen ? 'Hotel system offline since ' + fmtTime(s.last_seen) : 'Hotel system not connected yet' };
    },
    refunds() { return this.payments.filter(p => p.status === 'refund_needed'); },
    async save(body, msg) {
      this.busy = true;
      try { await this.api('POST', '/settings', body); this.toast(msg); await this.loadStatus(); }
      catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async newCode() {
      try { this.code = (await this.api('POST', '/pairing-code')).code; } catch (e) { this.toast(e.message, true); }
    },
  };
}
