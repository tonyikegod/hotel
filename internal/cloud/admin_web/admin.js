const naira = k => '₦' + ((k || 0) / 100).toLocaleString('en-NG', { maximumFractionDigits: 0 });
const fmtTime = s => s ? new Date(s).toLocaleString('en-GB', { timeZone:'Africa/Lagos', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '';
const label = s => (s || '').replace(/_/g, ' ');
const PAYSTACK = { ready: 'Ready', no_subaccount: 'No subaccount', off: 'Off' };
const BILL = { free: ['Free, no end date', 'checked_in'], trial: ['Trial', 'online'], active: ['Paid', 'checked_in'], past_due: ['Payment due', 'hold'], suspended: ['Unpaid, suspended', 'cancelled'] };
const toKobo = n => Math.round(Number(n || 0) * 100);

function admin() {
  return {
    // The token lives in sessionStorage: it is gone when the tab closes.
    token: sessionStorage.getItem('hms_admin') || '', me: null, email: '', password: '', error: '', needCode: false, mfaCode: '',
    drafts: [],
    totals: null, list: { hotels: [], total: 0, page: 1, pages: 1 },
    q: '', filter: 'all', page: 1, sel: null, audit: null, adminAudit: [], secret: null,
    suspendFor: null, reason: '', busy: false, toasts: [],
    prices: null, billing: null, extendDays: 7, extendReason: '',
    naira, fmtTime, label, paystack: p => PAYSTACK[p] || p,

    async init() { if (this.token) await this.refresh(); },
    async api(method, path, body) {
      const res = await fetch('/admin/api' + path, { method, headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + this.token }, body: body ? JSON.stringify(body) : undefined });
      const data = await res.json().catch(() => ({}));
      if (res.status === 401 && path !== '/login') { this.logout(); throw new Error('Please log in again'); }
      if (data.need_code) this.needCode = true;
      if (!res.ok) throw new Error(data.error || 'Error ' + res.status);
      return data;
    },
    toast(msg, bad) { const t = { id: Math.random(), msg, bad }; this.toasts.push(t); setTimeout(() => this.toasts = this.toasts.filter(x => x.id !== t.id), 5000); },
    async login() {
      this.error = '';
      try { const r = await this.api('POST', '/login', { email: this.email, password: this.password, code: this.mfaCode }); this.needCode = false; this.mfaCode = ''; this.token = r.token; sessionStorage.setItem('hms_admin', r.token); this.password = ''; await this.refresh(); }
      catch (e) { this.error = e.message; }
    },
    ...opsConsole(),
    logout() { sessionStorage.removeItem('hms_admin'); window.location.reload(); },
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
    async loadBilling(h) { try { const b = await this.api('GET', '/hotels/' + h.id + '/billing'); if(this.sel?.id===h.id)this.billing=b; } catch (e) { this.toast(e.message, true); } },
    async extend(h) {
      this.busy = true;
      try {
        const r = await this.api('POST', '/hotels/' + h.id + '/billing/extend', { days: Number(this.extendDays), reason: this.extendReason });
        this.toast(h.name + ': now due ' + r.due_date); this.extendReason = '';
        await this.refresh(); await this.loadBilling(h);
        this.sel = this.list.hotels.find(x => x.id === h.id) || this.sel;
      } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async setFree(h, free) {
      this.busy = true;
      try {
        const r = await this.api('POST', '/hotels/' + h.id + '/billing/free', { free, reason: this.extendReason });
        this.toast(h.name + (free ? ': free with no end date' : ': free use ended, trial until ' + r.due_date)); this.extendReason = '';
        await this.refresh(); await this.loadBilling(h);
        this.sel = this.list.hotels.find(x => x.id === h.id) || this.sel;
      } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async open(h) {
      for(const k of ["invoices","attempts","changes","activity"])this.pages[k]=1;
      this.audit = null; this.secret = null; this.billing = null; this.sel = h; this.suspendFor = null; this.extendReason = "";
      this.loadBilling(h);
      try { const a = await this.api('GET', '/hotels/' + h.id + '/audit'); if(this.sel?.id===h.id)this.audit=a; } catch (e) { this.toast(e.message, true); }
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
    moreAudit:false, readingAudit:false,
    async loadAdminAudit(more=false) {
      if(this.readingAudit)return;
      this.readingAudit=true;
      try{
        const list=await this.api('GET','/audit'+(more?'?before='+this.adminAudit.at(-1).id:''));
        this.adminAudit=more?this.adminAudit.concat(list):list;
        this.moreAudit=list.length===300;
      }catch(e){this.toast(e.message,true)}finally{this.readingAudit=false}
    },
  };
}
// A plain-JS check outside Alpine: resetting a password locks the owner out
// until they get the new one, so ask first.
function confirmReset(h) { return window.confirm('Give ' + h.name + "'s owner a new password? Their old password stops working at once."); }

const NAV = [
 ['home','Overview','M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z'],
 ['hotels','Hotels','M4 21V4a1 1 0 011-1h10v18M15 9h5v12M2 21h20M8 7h3M8 11h3M8 21v-6h3v6'],
 ['locations','Locations','M20 10c0 6-8 12-8 12S4 16 4 10a8 8 0 1116 0M15 10a3 3 0 11-6 0 3 3 0 016 0'],
 ['drafts','Registrations','M15 21v-2a5 5 0 00-5-5H7a5 5 0 00-5 5v2M13 7a4 4 0 11-8 0 4 4 0 018 0M19 8v6M16 11h6'],
 ['tasks','Follow-ups','M8 4H5v17h14V4h-3M9 2h6v4H9z M8 13l3 3 5-6'],
 ['messages','Messages','M4 4h16a1 1 0 011 1v11a1 1 0 01-1 1H9l-6 4V5a1 1 0 011-1M7 9h10M7 13h6'],
 ['payments','Payments','M3 5h18v14H3zM3 10h18M7 15h2M12 15h2'],
 ['prices','Subscriptions','M5 3h14v18l-3-2-4 2-4-2-3 2zM9 8h6M9 12h6M9 16h3'],
 ['featured','Featured hotels','M12 2l3 6 7 1-5 5 1 7-6-3-6 3 1-7-5-5 7-1z'],
 ['guide','Hotel guide','M12 21s7-6 7-11a7 7 0 10-14 0c0 5 7 11 7 11zM9 10h6M12 7v6'],
 ['directory','Directory & leads','M3 5h7l2 2h9v13H3zM8 12h8M8 16h5'],
 ['reviews','Guest reviews','M12 21C-5 10 6-2 12 6c6-8 17 4 0 15z'],
 ['delivery','Integrations','M8 3v6M16 3v6M5 9h14v2a7 7 0 01-14 0zM12 18v4'],
 ['site','Google & adverts','M4 10v4h4l7 5V5l-7 5zM18 9q3 3 0 6'],
 ['health','System health','M3 12h3l2-5 4 11 3-8 2 2h4M12 21C4 15 2 11 2 8a5 5 0 0110-2 5 5 0 0110 2c0 3-2 7-10 13z'],
 ['audit','Admin activity','M3 12h4l3-8 4 16 3-8h4']
];
const FILTERS={all:'All hotels',open:'Booking open',paused:'Booking paused',offline:'Offline 24h+',suspended:'Suspended',edge:'Hotel PC',cloud:'Cloud only',paid:'Paid plan',trial:'Free trial',unpaid:'Payment due',pin:'Missing pin',missing:'Needs setup',photos:'No photos',rooms:'No rooms',ready:'Paystack ready',listed:'Public listing',verified:'Listing verified',featured:'Featured',owner:'Phone verified',wa:'WhatsApp on',sent:'SMS used',smsFailed:'SMS errors',failed:'Failed sends',recent:'New this period',notify:'Guest alerts off',tasks:'Open follow-ups'};
const sumBy=(items,key)=>items.reduce((n,h)=>n+(Number(h[key])||0),0);
const dayLabel=d=>new Date(d+'T12:00:00Z').toLocaleDateString('en-GB',{day:'numeric',month:'short',timeZone:'Africa/Lagos'});
const localDay=d=>new Date(d).toLocaleDateString('sv-SE',{timeZone:'Africa/Lagos'});
const blankProvider=()=>({channel:'',key:'',chat:'',device:'',templates:'',sender:'',route:'generic',from:'',host:'',port:'587',user:'',password:''});
function opsConsole(){
 return {
  nav:NAV,GSTATES:['Abia','Adamawa','Akwa Ibom','Anambra','Bauchi','Bayelsa','Benue','Borno','Cross River','Delta','Ebonyi','Edo','Ekiti','Enugu','FCT','Gombe','Imo','Jigawa','Kaduna','Kano','Katsina','Kebbi','Kogi','Kwara','Lagos','Nasarawa','Niger','Ogun','Ondo','Osun','Oyo','Plateau','Rivers','Sokoto','Taraba','Yobe','Zamfara'],filters:FILTERS,drawer:false,tab:'home',op:null,days:30,loading:false,loadError:'',generation:0,
  rows:[],delivery:null,region:'',city:'',sortKey:'joined',towns:false,areaQuery:'',payFilter:'',payQuery:'',auditQuery:'',
  channel:'SMS',hover:-1,taskRows:[],tasksClosed:false,taskHotel:'',taskTitle:'',taskDue:'',urgent:false,provider:blankProvider(),testPhone:'',waPhone:'',waTemplate:'',providerNames:{sms:'Termii SMS',email:'SMTP email',whatsapp:'WhatsApp',telegram:'Telegram'},
  dayLabel,localDay,sumBy,
  pages:{},sizes:{},
  pageSize(k){return this.sizes[k]||20},
  lastPage(k,n){return Math.max(1,Math.ceil(n/this.pageSize(k)))},
  current(k,n){return Math.min(this.pages[k]||1,this.lastPage(k,n))},
  chunk(k,items=[]){
    if(!items)return [];
    const size=this.pageSize(k), start=(this.current(k,items.length)-1)*size;
    return items.slice(start,start+size)
  },
  rangeText(k,n){
    const size=this.pageSize(k),start=(this.current(k,n)-1)*size;
    return (start+1)+'–'+Math.min(start+size,n)+' of '+this.number(n)
  },
  turn(k,p,el){
    this.pages[k]=p;
    const panel=el.closest('.pager').parentElement;
    const start=panel.previousElementSibling;
    if(start?.classList.contains('tablewrap'))start.scrollIntoView({block:'start'});
    else panel.parentElement.scrollIntoView({block:'start'});
  },
  areaList(){return this.areas(this.towns).filter(v=>v.label.toLowerCase().includes(this.areaQuery.toLowerCase()))},
  paymentList(){return this.op.payments.filter(p=>(!this.payFilter||p.Status===this.payFilter)&&[this.name(p.Hotel),p.Reference,p.Booking].join(' ').toLowerCase().includes(this.payQuery.toLowerCase()))},
  auditList(){return this.adminAudit.filter(e=>JSON.stringify(e).toLowerCase().includes(this.auditQuery.toLowerCase()))},
  icon(k){return NAV.find(n=>n[0]===k)?.[2]||''},
  title(){return NAV.find(n=>n[0]===this.tab)?.[1]||'Overview'},
  initials(s){return String(s||'').trim().split(/\s+/).slice(0,2).map(n=>n[0]).join('').toUpperCase()},
  name(id){return this.rows.find(h=>h.id===id)?.name||'Hotel '+id},
  number(v){return Number(v||0).toLocaleString('en-NG')},
  async navigate(tab){
   if(this.tab!==tab)this.pages={};
   this.tab=tab; this.drawer=false;this.sel=null;this.secret=null;this.suspendFor=null;this.provider=blankProvider();this.testPhone=this.waPhone=this.waTemplate='';
   window.scrollTo(0,0);
   if(tab==='prices')this.loadPrices();
   if(tab==='audit')this.loadAdminAudit();
   if(tab==='tasks')this.fetchTasks();
   if(tab==='drafts'){try{this.drafts=await this.api('GET','/drafts')}catch(e){this.toast(e.message,true)}}
  },
  async refresh(fresh=false){
   const g=++this.generation; this.loading=true; this.loadError='';this.hover=-1;
   try{
    const user=await this.api('GET','/me');
    if(user.role!=='super'){ // a reviewer sees only the hotel guide
     this.nav=NAV.filter(n=>n[0]==='guide');this.tab='guide';this.me=user;return;
    }
    const totals=await this.api('GET','/totals'+(fresh?'?fresh=1':''));
    const path='/operations?days='+this.days;
    const [op,delivery]=await Promise.all([this.api('GET',path),this.api('GET','/delivery')]);
    let rows=op.hotels;
    for(let p=2;p<=op.pages;p++)rows=rows.concat((await this.api('GET',path+'&page='+p)).hotels);
    if(this.generation!==g)return;
    this.rows=rows;this.op=op;this.delivery=delivery;this.totals=totals;this.me=user;this.taskDue ||= op.today;
    this.list.hotels=rows;
    if(this.sel)this.sel=rows.find(x=>x.id===this.sel.id)||null;
    if(fresh)await this.navigate(this.tab);
   }catch(e){this.loadError=e.message;this.error=e.message;this.toast(e.message,true)}
   finally{if(this.generation===g)this.loading=false}
  },
  matches(h,f){
   switch(f){
    case 'edge':case 'cloud':return h.mode===f;
    case 'open':return h.booking_open;case 'paused':return !h.booking_open;
    case 'unpaid':return ['past_due','suspended'].includes(h.billing_state);
    case 'trial':return h.billing_state==='trial';case 'paid':return h.billing_state==='active';
    case 'offline':return h.offline_long;case 'suspended':return h.suspended;
    case 'ready':return h.paystack==='ready';case 'photos':return !h.photos;case 'rooms':return !h.rooms&&!h.stats_error;
    case 'pin':return !h.Pin;case 'listed':return h.Listed;case 'verified':return h.Verified;
    case 'owner':return h.PhoneVerified;case 'wa':return h.WhatsApp;case 'featured':return h.Featured;
    case 'missing':return !h.Listed;case 'sent':return h.SMS>0;case 'smsFailed':return h.SMSFailed>0;case 'failed':return h.Failed>0;
    case 'recent':return localDay(h.created_at)>=this.op.daily[0].Day;
    case 'notify':return !h.Notify;case 'tasks':return h.Tasks>0;default:return true;
   }
  },
  cities(){return [...new Set(this.rows.filter(h=>!this.region||(h.State||'Unspecified')===this.region).map(h=>h.city||'Unspecified'))].sort()},
  states(){return [...new Set(this.rows.map(h=>h.State||'Unspecified'))].sort()},
  filtered(){
   const q=this.q.trim().toLowerCase(),key=this.sortKey;
   return this.rows.filter(h=>(!this.region||this.region===(h.State||'Unspecified'))&&(!this.city||this.city===(h.city||'Unspecified'))&&this.matches(h,this.filter)&&[h.name,h.slug,h.phone,h.owner_email,h.city,h.State,h.Area,h.Address].join(' ').toLowerCase().includes(q))
    .sort((a,b)=>key==='joined'?b.id-a.id:key==='name'?a.name.localeCompare(b.name):b[key]-a[key]||b.id-a.id);
  },
  browse(filter='all',region='',city=''){
   this.filter=filter;this.region=region;this.city=city;this.q='';this.page=1;this.sortKey=filter==='sent'?'SMS':'joined';this.navigate('hotels')
  },
  areas(towns=false){
   const rec=new Map();
   for(const h of this.rows){
    const state=h.State||'Unspecified',city=towns?(h.city||'Unspecified'):'',key=JSON.stringify([state,city]);
    if(!rec.has(key))rec.set(key,{key,state,city,label:towns?city+', '+state:state,total:0,open:0,sms:0,rooms:0});
    const v=rec.get(key);v.total++;v.open+=Number(h.booking_open);v.sms+=h.SMS;v.rooms+=h.rooms;
   }
   return [...rec.values()].sort((a,b)=>b.total-a.total||a.label.localeCompare(b.label))
  },
  count(k){return this.rows.filter(h=>this.matches(h,k)).length},
  draftCount(){return Object.values(this.op.stages).reduce((a,b)=>a+b,0)},
  cards(){
   const d=this.op.daily,n=this.rows.length;
   return [
    ['hotels','Registered hotels',n,'+'+sumBy(d,'Joined')+' this period',()=>this.browse()],
    ['locations','Booking open',this.count('open'),this.count('paused')+' paused',()=>this.browse('open')],
    ['messages','SMS accepted',sumBy(d,'SMS'),this.count('sent')+' hotels using SMS',()=>{this.channel='SMS';this.navigate('messages')}],
    ['drafts','Unfinished sign-ups',this.draftCount(),this.op.stages.review+' at final review',()=>this.navigate('drafts')]
   ]
  },
  series(){return this.op.daily.map(d=>d[this.channel])},
  scale(){return Math.max(4,Math.ceil(Math.max(...this.series())/4)*4)},
  chart(area=false){
   const vals=this.series(),scale=this.scale();
   const line=vals.map((n,i)=>(i?'L':'M')+(600*i/(vals.length-1))+' '+(162-160*n/scale)).join(' ');
   return line+(area?' L600 162 L0 162 Z':'')
  },
  point(e){const b=e.currentTarget.getBoundingClientRect();this.hover=Math.max(0,Math.min(this.op.daily.length-1,Math.round((e.clientX-b.left)/b.width*(this.op.daily.length-1))))},
  colors:['#127b65','#78ba99','#e7aa53','#d55d56'],
  plans(){return ['paid','trial','unpaid'].map((f,i)=>({f,n:this.count(f),label:['Paid','In trial','Payment due'][i],color:this.colors[i===2?2:i]}))},
  ring(){let start=0;const segments=this.plans().map(p=>{const prev=start; start+=p.n*100/Math.max(1,this.rows.length);return p.color+' '+prev+'% '+start+'%'});return 'conic-gradient('+segments.join(',')+',#ecf0ee 0)'},
  async fetchTasks(more=false){
   if(!more)this.pages.tasks=1;
   try{const last=more?this.taskRows.at(-1)?.ID:0;const rows=await this.api('GET','/tasks?closed='+(this.tasksClosed?1:0)+'&before='+last);this.taskRows=more?this.taskRows.concat(rows):rows;this.moreTasks=rows.length===100}
   catch(e){this.toast(e.message,true)}
  },
  moreTasks:false,
  async saveTask(t){
   this.busy=true;
   try{
    await this.api('POST','/tasks',t?{action:t.Closed?'reopen':'close',id:t.ID,hotel:t.Hotel}:{action:'create',hotel:Number(this.taskHotel),due:this.taskDue,priority:this.urgent?'urgent':'normal',subject:this.taskTitle});
    this.taskTitle='';this.urgent=false;this.tasksClosed=false;await this.fetchTasks();await this.refresh();this.toast('Follow-up updated')
   }catch(e){this.toast(e.message,true)}finally{this.busy=false}
  },
  editDelivery(channel){
   this.toasts=[];
   const d=this.delivery;this.provider={...blankProvider(),channel,chat:d.chat,device:d.device,templates:d.templates.split(',').join('\n'),sender:d.sender,route:d.route,host:d.host||d.hosts[0],port:['465','587'].includes(d.port)?d.port:'587',from:d.from}
  },
  async changeProvider(channel,reset=false){
   if(!confirm((reset?'Restore server defaults for ':'Change the platform provider for ')+channel+'? This affects every hotel.'))return;
   this.busy=true;
   try{
    this.delivery=await this.api('POST','/delivery',reset?{channel,reset:true}:this.provider);
    this.provider=blankProvider();this.waTemplate='';this.toast(reset?'Server defaults restored.':'Settings saved. Send a test to verify the connection.')
   }catch(e){this.toast(e.message,true)}finally{this.provider.password='';this.provider.key='';this.busy=false}
  },
  async testDelivery(channel){
   const to=channel==='whatsapp'?this.waPhone:channel==='sms'?this.testPhone:'';
   const target=channel==='telegram'?'Telegram chat '+this.delivery.chat:channel==='email'?this.me.email:to;
   if(!confirm('Send one '+(to?'paid ':'')+this.providerNames[channel]+' test to '+target+'?'))return;
   this.busy=true;
   try{await this.api('POST','/delivery/test',{channel,to,template:channel==='whatsapp'?this.waTemplate:''});this.toast('Provider accepted the test. Check the destination.')}
   catch(e){this.toast(e.message,true)}finally{this.busy=false;this.refresh()}
  },
  async exportTable(kind){
   const data={
    hotels:()=>[['Hotel','State','City','Area','Mode','Rooms','Subscription','Booking open','Registered'],...this.filtered().map(h=>[h.name,h.State,h.city,h.Area,h.mode,h.rooms,h.billing_state,h.booking_open,h.created_at])],
    messages:()=>[['Hotel','SMS','Failed SMS','Email','WhatsApp','Failed attempts','Last attempt','From','To'],...[...this.rows,{...this.op.platform,name:'Platform'}].map(h=>[h.name,h.SMS,h.SMSFailed,h.Email,h.WA,h.Failed,h.LastSend,this.op.daily[0].Day,this.op.today])],
    locations:()=>[['Location','Hotels','Booking open','Rooms','SMS'],...this.areas(this.towns).filter(v=>v.label.toLowerCase().includes(this.areaQuery.toLowerCase())).map(v=>[v.label,v.total,v.open,v.rooms,v.sms])],
    daily:()=>[['Day','New hotels','SMS','Email','WhatsApp','Failures'],...this.op.daily.map(d=>[d.Day,d.Joined,d.SMS,d.Email,d.WA,d.Failed])]
   }[kind]();
   const quote=v=>'"'+String(v??'').replace(/^(\s*[=+@-])/,"'$1").replaceAll('"','""')+'"';
   const url=URL.createObjectURL(new Blob(['\ufeff'+data.map(r=>r.map(quote).join(',')).join('\r\n')],{type:'text/csv;charset=utf-8'}));
   const a=document.createElement('a');a.href=url;a.download='ghms-'+kind+'-'+this.op.today+'.csv';a.click();setTimeout(()=>URL.revokeObjectURL(url),1000)
  }
 }
}
