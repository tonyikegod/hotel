// Adverts and visitor measurement (T80). app.js loads this file only when the
// admin has set a tracker, after the page is ready. Nothing outside is loaded
// until the visitor says yes, and the yes can be taken back.
(()=>{
const set=JSON.parse(document.body.dataset.ads),KEY='ads-choice',secure=location.protocol==='https:'?';secure':'';
let choice;try{choice=JSON.parse(localStorage.getItem(KEY))}catch{}
// Ask again after six months, or when another company is added.
const fresh=choice&&choice.names===set.names&&Date.now()-choice.at<15552e6;
const blocked=navigator.globalPrivacyControl===true; // the browser already says no
const on=set.ga||set.gads||set.meta||set.tiktok||set.bing;
let running=false;

function decide(yes){
 try{localStorage.setItem(KEY,JSON.stringify({yes,names:set.names,at:Date.now()}))}catch{}
 document.querySelector('.ask')?.remove();
 if(yes)return run();
 // Taking back a yes: forget their marks on this site, then start clean.
 for(const c of document.cookie.split(';')){const n=c.split('=')[0].trim();
  if(/^(_ga|_gid|_gcl|_fbp|_fbc|_ttp|_tt_|ttcsid|_uet|_clck|_clsk)/.test(n))for(const d of ['',';domain='+location.hostname,';domain=.'+location.hostname])document.cookie=n+'=;path=/;max-age=0'+d+secure}
 if(running)location.reload();
}
function ask(){
 if(document.querySelector('.ask'))return;
 const css=document.createElement('style');
 css.textContent='.ask{position:fixed;z-index:1600;left:16px;right:16px;bottom:16px;max-width:560px;margin:0 auto;padding:16px 18px;background:#fff;color:#0f172a;border:1px solid #cbd5e1;border-radius:16px;box-shadow:0 10px 40px #0f172a2e;font-size:15px;line-height:1.45}.ask p{margin:0 0 4px;font-weight:600}.ask p+p{margin-bottom:12px;font-weight:400;font-size:14px}.ask div{display:flex;gap:10px}.ask button{flex:1;min-height:46px;margin:0}@media(max-width:860px){.ask{bottom:calc(76px + env(safe-area-inset-bottom))}}';
 const box=document.createElement('section');box.className='ask';box.setAttribute('aria-label','Your choice on cookies');
 const p=document.createElement('p'),more=document.createElement('a');more.href='/privacy#adverts';more.textContent='More about this';
 const why=document.createElement('p');
 p.textContent='May '+set.names+' use cookies here?';why.append('It shows us which adverts work. The site works the same if you say no. ',more);
 const row=document.createElement('div');
 for(const [t,yes] of [['No thanks',false],['Allow',true]]){const b=document.createElement('button');b.type='button';b.className='light';b.textContent=t;b.onclick=()=>decide(yes);row.append(b)}
 box.append(p,why,row);document.head.append(css);document.body.append(box);
}

const add=src=>{const s=document.createElement('script');s.async=true;s.src=src;document.head.append(s);return s};
// The address sent to Google: the page, and only the marks an advert added.
function here(){
 const keep=new URLSearchParams();
 for(const [k,v] of new URLSearchParams(location.search))if(/^(utm_[a-z_]+|gclid|gbraid|wbraid|gad_source|fbclid|ttclid|msclkid)$/.test(k))keep.set(k,v);
 return location.origin+location.pathname+(keep.size?'?'+keep:'');
}
function run(){
 if(running||!on)return;running=true;
 if(set.ga||set.gads){
  window.dataLayer=window.dataLayer||[];window.gtag=function(){dataLayer.push(arguments)};
  gtag('consent','default',{ad_storage:'granted',ad_user_data:'granted',ad_personalization:'granted',analytics_storage:'granted'});
  gtag('js',new Date());gtag('set',{page_location:here()});
  if(set.ga)gtag('config',set.ga);
  if(set.gads)gtag('config',set.gads);
  add('https://www.googletagmanager.com/gtag/js?id='+(set.ga||set.gads));
 }
 if(set.meta){
  const f=window.fbq=function(){f.callMethod?f.callMethod.apply(f,arguments):f.queue.push(arguments)};
  window._fbq=window._fbq||f;f.push=f;f.loaded=true;f.version='2.0';f.queue=[];
  fbq('set','autoConfig',false,set.meta); // don't read buttons and forms by itself
  fbq('init',set.meta);fbq('track','PageView');
  add('https://connect.facebook.net/en_US/fbevents.js');
 }
 if(set.tiktok){
  window.TiktokAnalyticsObject='ttq';const t=window.ttq=window.ttq||[],url='https://analytics.tiktok.com/i18n/pixel/events.js',id=set.tiktok;
  t.methods=['page','track','identify','instances','debug','on','off','once','ready','alias','group','enableCookie','disableCookie','holdConsent','revokeConsent','grantConsent'];
  t.setAndDefer=(o,m)=>{o[m]=function(){o.push([m].concat([].slice.call(arguments)))}};
  for(const m of t.methods)t.setAndDefer(t,m);
  t.instance=i=>{const e=t._i[i]||[];for(const m of t.methods)t.setAndDefer(e,m);return e};
  t._i={[id]:[]};t._i[id]._u=url;t._t={[id]:+new Date};t._o={[id]:{}};
  t.page();add(url+'?sdkid='+id+'&lib=ttq');
 }
 if(set.bing){
  window.uetq=window.uetq||[];uetq.push('consent','default',{ad_storage:'granted'});
  add('https://bat.bing.com/bat.js').onload=()=>{const o={ti:set.bing,enableAutoSpaTracking:false,q:window.uetq};window.uetq=new UET(o);uetq.push('pageLoad')};
 }
 if(location.pathname==='/find'&&new URLSearchParams(location.search).get('q'))say('search');
 if(/^\/directory\/hotel\//.test(location.pathname))say('view');
}
// What people do, by each company's own name for it. Never who, or what they typed.
const NAMES={search:['search','Search','Search'],view:['view_item','ViewContent','ViewContent'],call:['contact','Contact','Contact'],directions:['get_directions','FindLocation','FindLocation'],list:['generate_lead','Lead','Lead']};
function say(what){
 if(!running)return;const [g,m,t]=NAMES[what];
 if(set.ga)gtag('event',g,{send_to:set.ga,transport_type:'beacon'});
 const label={list:set.gads_list,call:set.gads_call}[what];
 if(set.gads&&label)gtag('event','conversion',{send_to:set.gads+'/'+label,transport_type:'beacon'});
 if(set.meta)fbq('track',m);
 if(set.tiktok)ttq.track(t);
 if(set.bing)uetq.push('event',g,{});
}
document.addEventListener('click',e=>{
 const a=e.target.closest('a[href]');if(!a)return;
 if(a.protocol==='tel:'||a.dataset.tap==='whatsapp')say('call');
 else if(/(^|\.)google\.[a-z.]+$/.test(a.hostname)&&a.pathname.startsWith('/maps'))say('directions');
 else if(a.hostname===location.hostname&&a.pathname==='/signup')say('list');
},true);

document.querySelectorAll('[data-ads-choice]').forEach(b=>{b.hidden=false;b.onclick=ask});
// Ask once the person has started to use the page, not while they look at it.
if(on&&!blocked){
 if(fresh){if(choice.yes)run()}
 else{
  const acts=['scroll','pointerup','keydown'],soon=()=>{acts.forEach(a=>removeEventListener(a,soon));clearTimeout(late);setTimeout(ask,600)},late=setTimeout(soon,6000);
  acts.forEach(a=>addEventListener(a,soon,{passive:true}));
 }
}
})();
