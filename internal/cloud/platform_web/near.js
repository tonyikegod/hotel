// Home starts nearby discovery automatically; permission remains the visitor's choice.
// ---- finding the device
const pause=ms=>new Promise(ok=>setTimeout(ok,ms));
const permission=()=>Promise.resolve(navigator.permissions?.query({name:'geolocation'})).catch(()=>{});
// Phones find themselves in two ways: quickly from masts and Wi-Fi, or exactly
// from satellites. This asks for the quick one, starts the exact one when the
// first is slow, fails or is too rough, and as a last try takes where the
// phone was in the past half hour. good: how exact, in metres, is enough.
// Rejects with {why}: denied, unavailable, timeout, unanswered, insecure, missing.
async function position({good=300}={}){
 if(!window.isSecureContext)throw {why:'insecure'};
 if(!navigator.geolocation)throw {why:'missing'};
 const may=await permission(),allowed=may?.state==='granted';
 return new Promise((ok,no)=>{
  let best,over,exact,left=0,last='timeout';const clocks=[];
  const end=(f,v)=>{if(over)return;over=true;clocks.forEach(clearTimeout);f(v)};
  const after=(ms,f)=>clocks.push(setTimeout(()=>over||f(),ms));
  const ask=(options,then)=>{left++;navigator.geolocation.getCurrentPosition(p=>{
   left--;if(over)return;
   if(!best||p.coords.accuracy<best.coords.accuracy)best=p;
   if(p.coords.accuracy<=good)return end(ok,p);
   after(good<300?20000:8000,()=>end(ok,best)); // a rough answer now beats an exact one much later
   then();
  },e=>{
   left--;if(over)return;
   if(e.code===1)return best?end(ok,best):end(no,{why:'denied'});
   last=e.code===2?'unavailable':'timeout';then();
  },options)};
  const done=()=>{
   if(!exact)return closer();
   if(left)return;
   if(best)return end(ok,best);
   const why=last;ask({enableHighAccuracy:false,timeout:5000,maximumAge:0},()=>end(best?ok:no,best||{why}));
  };
  const closer=()=>{if(exact)return;exact=true;ask({enableHighAccuracy:true,timeout:20000,maximumAge:60000},done)};
  ask({enableHighAccuracy:false,timeout:10000,maximumAge:good<300?0:60000},done);
  if(allowed)after(4000,closer);
  else if(may)may.onchange=()=>may.state==='granted'&&after(4000,closer); // not while its question is still open
  after(allowed?40000:90000,()=>end(best?ok:no,best||{why:allowed?'timeout':'unanswered'})); // some browsers never answer at all
 });
}
// What went wrong, and what to do about it on this device.
function whyNot(why){
 const ua=navigator.userAgent,ios=/iPhone|iPad|iPod/.test(ua)||navigator.platform==='MacIntel'&&navigator.maxTouchPoints>1,phone=ios||/Android/.test(ua);
 const app=/FBAN|FBAV|FB_IAB|Instagram|Line\/|TikTok|musical_ly|Twitter|; wv\)/.test(ua),name=/CriOS/.test(ua)?'Chrome':/FxiOS/.test(ua)?'Firefox':'Safari';
 if(app&&why!=='timeout')return 'This page is open inside another app, which can’t share your location. Open '+location.host+' in '+(ios?'Safari':'Chrome')+' and try again.';
 return {
  denied:'Location is off for this site. '+(ios?'On your iPhone, open Settings, Privacy & Security, Location Services. Turn it on, and allow it for '+name+'.':phone?'Tap the icon beside the web address, then Permissions, and allow Location.':'Click the icon beside the web address and allow Location.')+' Then try again.',
  unavailable:phone?'Your phone couldn’t tell where it is. Check that Location is switched on in its settings, then try again.':'This computer couldn’t tell where it is. Turn on its Wi-Fi and location setting, then try again.',
  timeout:'Finding you took too long. The signal may be weak here: move near a window or outside, then try again.',
  unanswered:'We’re still waiting for your answer. Try again, and choose Allow when your browser asks.',
  insecure:'Location works only on our secure address. Open https://'+location.host+' and try again.',
  missing:'This browser can’t share a location.',
 }[why]||'Something went wrong while finding you. Please try again.';
}

// its own styles, next to it: the home page carries only what shows at once
{const me=document.currentScript?.src;if(me&&!document.querySelector('link[href$="/near.css"]')){const l=document.createElement('link');l.rel='stylesheet';l.href=me.replace(/near\.js$/,'near.css');document.head.append(l)}}
(()=>{
const near=el('near'),hint=el('hint');if(!near||!hint)return;
const box=el('nearest'),home=!!box,words=near.lastChild.textContent,said=[...hint.childNodes];
const make=(tag,text,cls)=>{const n=document.createElement(tag);if(text)n.textContent=text;if(cls)n.className=cls;return n};
const link=(text,href,cls)=>{const a=make('a',text,cls);a.href=href;return a};
const post=(url,v)=>fetch(url,{method:'POST',body:new URLSearchParams(v)});
const away=m=>m<950?Math.max(10,Math.round(m/10)*10)+' m':(m/1000).toFixed(m<99500?1:0)+' km';
const naira=k=>'₦'+Math.floor(k/100).toLocaleString('en-NG');
const hotels=n=>n===1?'1 hotel':n.toLocaleString('en-NG')+' hotels';
// ---- what the hotel must have (#278). "Hotels near me with a pool" keeps the
// pool from the search page to the answer, and each thing can be tapped off.
const HAS={wifi:'Wi-Fi',pool:'Swimming pool',parking:'Parking',restaurant:'Restaurant',bar:'Bar',gym:'Gym',ac:'Air conditioning',power:'Power backup',events:'Event space'},QUICK=['power','wifi','pool','parking','ac'];
const wanted=q=>({has:[...new Set(q.getAll('has').join(',').split(','))].filter(k=>HAS[k]),max:/^\d{1,9}$/.test(q.get('max')||'')?q.get('max'):''});
let want=wanted(new URLSearchParams(location.search));
const wantWords=()=>{const w=want.has.map(k=>({wifi:'Wi-Fi',pool:'a swimming pool',restaurant:'a restaurant',bar:'a bar',gym:'a gym',events:'an event space'}[k]||HAS[k].toLowerCase()));return w.length>1?w.slice(0,-1).join(', ')+' and '+w.at(-1):w[0]||''};
const FAR=50000; // metres: past this, "near you" would not be true
let help,me,list=[],page=1,busy=false,view,chosen=0,hush=false;
// A reading is at most a minute old: we ask for no older one. Its own clock is
// not always the phone's (satellites, a wrong date, old Safari), so a stamp that
// can't be true counts as a minute old, not as years.
const stamp=t=>{const now=Date.now();return t<=now&&now-t<6e4?t:t>now&&t-now<6e4?now:now-6e4};
const sample=p=>({latitude:p.coords.latitude,longitude:p.coords.longitude,accuracy:p.coords.accuracy,measuredAt:stamp(p.timestamp)}); // hush: look again without a sign of it

const say=(...x)=>hint.replaceChildren(...x);
// asked: somebody tapped. While it looks by itself the button stays as it is,
// and a tap then only means: tell me how it goes.
let asked=false;
const work=text=>{busy=!!text;document.querySelector('.near-show')?.classList.toggle('looking',busy&&!hush&&(asked||!box?.hidden));if(!asked&&text)return;if(text&&home&&near.lastChild.offsetParent===null)say(text);near.lastChild.textContent=text||words;text?near.setAttribute('aria-busy','true'):near.removeAttribute('aria-busy')};

// ---- when it didn't work: say why, try again, or choose a place
const STATES='Abia,Adamawa,Akwa Ibom,Anambra,Bauchi,Bayelsa,Benue,Borno,Cross River,Delta,Ebonyi,Edo,Ekiti,Enugu,FCT,Gombe,Imo,Jigawa,Kaduna,Kano,Katsina,Kebbi,Kogi,Kwara,Lagos,Nasarawa,Niger,Ogun,Ondo,Osun,Oyo,Plateau,Rivers,Sokoto,Taraba,Yobe,Zamfara'.split(',');
function choose(){
 const f=make('form',null,'n-pick'),t=make('label','Town or area'),q=make('input'),s=make('label','State'),o=make('select'),b=make('button','Show hotels');
 f.action='/find';q.name='q';q.autocomplete='off';q.placeholder='Like Effurun';q.enterKeyHint='search';o.name='state';
 o.append(new Option('Any state',''),...STATES.map(x=>new Option(x==='FCT'?'Abuja (FCT)':x,x)));
 t.append(q);s.append(o);f.append(make('b','Or choose your area'),t,s,b);
 f.onsubmit=e=>{if(!q.value.trim()&&!o.value){e.preventDefault();q.focus()}};
 return f;
}
function trouble(text,again=locate){
 help?.remove();say(text+' ');
 const b=make('button','Try again','light');b.type='button';b.onclick=()=>again(true);
 help=make('div',null,'n-help');
 const field=document.querySelector('input[name=q]');
 if(field){
  const type=make('button','Type a place','light');type.type='button';type.onclick=()=>{help.remove();help=null;say(...said);field.focus()};
  help.append(type,b);
 }else help.append(b,choose());
 hint.after(help);
}

// ---- find them, then the hotels
async function locate(tapped){
 asked=tapped||busy&&asked;
 if(busy){if(tapped)work('Finding you…');return}
 work('Finding you…');help?.remove();help=null;
 if(tapped&&(await permission())?.state==='prompt')say('Your browser will ask to share your location. Choose Allow. Only this browser tab remembers it.');
 else if(tapped)say('');
 try{me=sample(await position({good:tapped?100:300}));sharper()}
 catch(e){
  work();if(home)box.hidden=true;
  if(e.why==='denied'){remember(false);forget()}
  if(!asked)return say(e.why==='denied'?'Location is off. Allow it in your browser settings, or enter a town.':whyNot(e.why))
  trouble(e.why==='denied'?'Location is off. Enter a hotel or town instead.':whyNot(e.why));
  if(e.why==='denied')permission().then(p=>{if(p)p.onchange=()=>{if(p.state==='granted'&&help)locate(true)}});
  return;
 }
 if(!home)return hop();
 remember(true);await show();
}
// Search and the directory show the answer on the home page. The position goes
// there in this tab's own memory and is wiped as it is read: never an address.
function hop(){
 try{sessionStorage.setItem('here',JSON.stringify([me.latitude,me.longitude,me.accuracy,me.measuredAt,want]));location.assign('/#nearest')}
 catch{location.assign('/find')}
 setTimeout(work,8000);
}
// The first answer comes quickly, from masts and Wi-Fi. Then the satellites
// are asked, up to three times, until the position is right to about 20 m;
// each better one moves the list and the distances without a sound.
const EXACT=20;let sharp=0;
function sharper(){
 const mine=++sharp;
 const once=n=>{
  if(!me||me.accuracy<=EXACT||n>2||mine!==sharp)return;
  navigator.geolocation.getCurrentPosition(p=>{
   if(mine!==sharp)return;const c=sample(p);
   if(c.accuracy<me.accuracy*.7){
    const moved=Math.hypot((c.latitude-me.latitude)*111320,(c.longitude-me.longitude)*111320*Math.cos(me.latitude*Math.PI/180));
    const was=me;me=c;if(home&&!busy&&(moved>10||c.accuracy<was.accuracy*.5))quietly(show);
   }
   once(n+1);
  },()=>once(n+1),{enableHighAccuracy:true,timeout:25000,maximumAge:0});
 };
 setTimeout(()=>once(0),300);
}
// again, but without moving the page or saying anything new
async function quietly(f){const was=asked;hush=true;asked=false;try{await f()}finally{asked=was;hush=false}}
const at=()=>({lat:me.latitude.toFixed(5),lng:me.longitude.toFixed(5)});
let asking; // one question at a time: a newer one ends the older
async function ask(n){
 asking?.abort('newer');const mine=asking=new AbortController();
 for(let i=0;;i++){
  const clock=setTimeout(()=>mine.abort('slow'),20000);
  try{
   const res=await fetch('/api/nearest',{method:'POST',body:new URLSearchParams({...at(),accuracy:String(me.accuracy),age_ms:String(Math.max(0,Date.now()-me.measuredAt)),page:n,...(want.has.length?{has:want.has.join(',')}:{}),...(want.max?{max:want.max}:{})}),signal:mine.signal});
   if(res.ok)return await res.json();
   if(res.status<500)throw {stop:true,busy:res.status===429};
   throw 0;
  }catch(e){if(i||e?.stop||!navigator.onLine||mine.signal.aborted)throw mine.signal.reason==='newer'?{newer:true}:e;await pause(1500)} // a weak signal: once more
  finally{clearTimeout(clock)}
 }
}
async function show(changed){
 work('Finding hotels…');
 let r;
 try{r=await ask(1)}
 catch(e){
  if(e?.newer)return;
  if(hush)return work();
  work();box.hidden=true;if(!asked)return say(...said);
  return trouble(!navigator.onLine?'We found you, but you’re offline. Connect to the internet, then try again.':e?.busy?'That was a lot of tries. Wait a minute, then try again.':'We found you, but the hotels didn’t load. Your connection may be slow.',()=>{asked=true;show()});
 }
 work();
 if(r.abroad){forget();box.hidden=true;return asked?trouble('You seem to be outside Nigeria, and all our hotels are in Nigeria.'):say(...said)}
 if(r.location_uncertain&&!r.around){forget();box.hidden=true;showcase({hotels:[]});
  if(!asked)return say('Your device only knows your location roughly. '+(r.in?'Estimated region: '+r.in.name+'. ':'')+'Enter your town or tap Near me to try again.');
  const old=Date.now()-me.measuredAt>12e4;
  trouble(old?'Your location is a few minutes old, so you may have moved.':'This device only knows roughly where you are, to within about '+away(me.accuracy)+'. That is too rough to say which hotels are close.');
  hint.append(r.in?'You are in '+r.in.name+'. ':phone()?'Go outside or near a window and try again, or type your town.':'Type your town, or use a phone.');
  if(r.in)hint.append(all(r.in));
  return}
 fill(r,changed);keep(r);
}

// ---- the answer stays (T147): a refresh, or coming back to the page, shows
// it at once instead of looking all over again. It is in this tab's own
// memory only, and gone when the tab is closed. A new look is taken only when
// the device says it has moved.
const KEEP=2*6e4;let looked=0;
function keep(r){try{sessionStorage.setItem('nearby',JSON.stringify({p:[me.latitude,me.longitude,me.accuracy,me.measuredAt],at:Date.now(),r,want}))}catch{}}
function forget(){try{sessionStorage.removeItem('nearby')}catch{}}
function kept(){
 try{
  const k=JSON.parse(sessionStorage.getItem('nearby')),age=Date.now()-k.at;
  if(age>=0&&age<KEEP&&k.p.length===4&&Date.now()-k.p[3]>=0&&Date.now()-k.p[3]<KEEP&&k.p.every(Number.isFinite)&&k.p[2]>0&&k.p[2]<=12000&&Array.isArray(k.r.hotels)&&k.r.area_aware)return k;
 }catch{}
 forget();
}
const between=(a,b)=>Math.hypot((a.latitude-b.latitude)*111320,(a.longitude-b.longitude)*111320*Math.cos(b.latitude*Math.PI/180));
// Where is the device now? Nothing on the page shows this question. It has
// moved when it is further away than half a kilometre and than both positions
// can be wrong; a much more exact position than a rough one counts too.
function moved(){
 looked=Date.now();
 navigator.geolocation?.getCurrentPosition(async p=>{
  const c=sample(p),was=me;if(busy||!was)return;
  if(between(c,was)<=Math.max(100,c.accuracy+was.accuracy)&&!(was.accuracy>500&&c.accuracy<=500)&&Date.now()-was.measuredAt<KEEP)return;
  me=c;const before=list;await quietly(show);
  if(list===before)me=was;else sharper(); // it didn't load: what they see is still for the old place
 },()=>{},{enableHighAccuracy:false,timeout:15000,maximumAge:60000});
}
// Back on this page after a while, perhaps on the road.
document.addEventListener('visibilitychange',()=>{if(home&&!document.hidden&&me&&!box.hidden&&Date.now()-looked>3e5)permission().then(p=>p?.state==='granted'&&moved())});

// ---- to WhatsApp (T110). It opens with the words ready; the visitor chooses
// who gets them and presses send. Nothing passes through this site.
const whatsapp=text=>'https://wa.me/?text='+encodeURIComponent(text);
const spot=(lat,lng)=>'https://www.google.com/maps/search/?api=1&query='+lat.toFixed(6)+','+lng.toFixed(6);
const shared=h=>whatsapp('*'+h.name.replaceAll('*','')+'*\n'+h.where+(h.lat&&!h.roughly?'\nMap: '+spot(h.lat,h.lng):'')+'\nMore: '+new URL(h.url.split('?')[0],location.origin));
for(const b of document.querySelectorAll('.n-send')){
 const label=b.textContent;b.hidden=false;
 b.onclick=async()=>{
  if(b.getAttribute('aria-busy'))return;
  b.setAttribute('aria-busy','true');b.textContent='Finding you…';help?.remove();help=null;
  if((await permission())?.state==='prompt')say('Your browser will ask to share your location. Choose Allow. WhatsApp then asks who to send it to.');
  try{
   const {coords:c}=await position({good:50}),off=Math.round(c.accuracy);
   if(off>20000)trouble('This device only knows roughly where you are, to within about '+away(off)+'. That is too rough to send.',()=>b.click());
   else{say('Opening WhatsApp. Choose who to send it to.');location.assign(whatsapp((off>1000?'I am roughly here, within about '+away(off):'I am here')+':\n'+spot(c.latitude,c.longitude)))}
  }catch(e){trouble(whyNot(e?.why),()=>b.click())}
  b.textContent=label;b.removeAttribute('aria-busy');
 };
}

// ---- the answer
const phone=()=>/Android|iPhone|iPad|Mobile/.test(navigator.userAgent);
const all=p=>link('See '+(p.n===1?'the hotel':'all '+hotels(p.n))+' in '+p.name,p.url);
function detected(r){
 const a=r.location;if(!a)return '';
 const labels=[...new Set([a.neighbourhood||a.local_admin,a.town,a.lga,a.state].filter(Boolean))].join(', ');
 return a.estimated?'near '+a.estimated+', '+labels:'in '+labels;
}
// The filters over the answer: the ones asked for, then the usual ones.
function filters(){
 let p=box.querySelector('.n-has');
 if(!p){p=make('div',null,'n-has');p.setAttribute('role','group');p.setAttribute('aria-label','Only hotels with');box.querySelector('.n-rough').after(p)}
 const keys=[...new Set([...want.has,...QUICK])];
 const at=document.activeElement?.dataset?.has;
 p.replaceChildren(...keys.map(k=>{
  const on=want.has.includes(k),b=make('button',HAS[k]);b.type='button';b.dataset.has=k;b.setAttribute('aria-pressed',on);
  b.onclick=()=>change({...want,has:on?want.has.filter(x=>x!==k):[...want.has,k]});return b;
 }));
 if(want.max){
  const n=+want.max,b=make('button',((n+1)%1000?'Up to ':'Under ')+'₦'+(n+((n+1)%1000?0:1)).toLocaleString('en-NG'));b.type='button';b.dataset.has='max';b.setAttribute('aria-pressed',true);b.onclick=()=>change({...want,max:''});p.append(b);
 }
 if(at)p.querySelector('[data-has="'+at+'"]')?.focus({preventScroll:true});
}
async function change(w){want=w;filters();box.setAttribute('aria-busy','true');const was=asked;asked=false;try{await show(true)}finally{asked=was;box.removeAttribute('aria-busy')}}
function fill(r,changed){
 filters();
 const q=s=>box.querySelector(s),far=r.hotels[0]?.m>FAR,rough=me.accuracy>30,area=detected(r);
 list=far?[]:r.hotels;page=1;chosen=0;view=null;
 if(!list.length&&!r.around&&(want.has.length||want.max)){ // nothing with that: say so, and keep the filters to tap off
  q('.nearest').hidden=q('.n-sum').hidden=q('.n-tell').hidden=q('.n-around').hidden=true;q('.n-more').replaceChildren();q('.n-next').hidden=true;
  q('#nearest-title').textContent='No hotel near you '+(want.has.length?'says it has '+wantWords():'gives a price that low');
  const off=q('.n-rough');off.hidden=false;off.textContent=(area?'Your location: '+area+'. ':'')+'We only count hotels whose place on the map we have checked'+(want.has.length?' and that say they have it':'')+'. Tap a filter to take it off.';
  const more=q('.n-all');more.hidden=!r.in;if(r.in){more.href=r.in.url+(want.has.length?'?has='+want.has.join(','):'');more.textContent=want.has.length?'See hotels in '+r.in.name+' with '+wantWords()+' →':all(r.in).textContent+' →'}
  box.hidden=false;box.classList.remove('waiting');showcase({hotels:[]});if(!changed&&asked){say('');el('nearest-title').focus({preventScroll:true});box.scrollIntoView({block:'start'})}
  return;
 }
 if(!list.length&&!r.around){
  box.hidden=true;showcase({hotels:[]});
  if(!asked)return say(area?'Your location: '+area+'. No checked hotel positions here yet.':'No checked hotel positions near you yet. Enter a town or try again.');
  say(...(area?['You are '+area+'. ']:[]),...(far?['The closest hotel we can measure is ',link(r.hotels[0].name,r.hotels[0].url),', '+away(r.hotels[0].m)+' away. ']:['We haven’t checked exact map positions near you yet. ']),...(r.in?[all(r.in)]:[]));
  return;
 }
 q('.nearest').hidden=q('.n-sum').hidden=q('.n-tell').hidden=!list.length;
 q('#nearest-title').textContent=list.length?(rough||want.has.length||want.max?'Hotels near you':'Nearest hotel to you'):(r.area_aware?'Hotels around ':'Hotels in ')+r.around.name;
 if(list.length){
  top(list[0]);
  q('.n-more').replaceChildren(...list.slice(1).map(h=>row(h,list.indexOf(h))));
  sum(r);
 }else q('.n-more').replaceChildren();
 // hotels known only by their address: never with a distance
 const a=q('.n-around');a.hidden=!r.around;
 if(r.around){
  const n=r.around.name;
  a.querySelector('h3').textContent=list.length?(r.area_aware?'Also around ':'Also in ')+n:'';a.querySelector('h3').hidden=!list.length;
  a.querySelector('p').textContent=r.around.evidence?'The addresses of these hotels point to this area. Nobody has checked them on the map, so we can’t say how far they are. Call before you go.':'We haven’t checked where '+(r.around.total===1?'this hotel is':'these '+hotels(r.around.total)+' are')+' on the map, so we can’t say how far '+(r.around.total===1?'it is.':'they are.')+(list.length?' One may be closer.':' They are listed here by address.');
  a.querySelector('ul').replaceChildren(...r.around.hotels.map(h=>row(h)));
  const m=a.querySelector('a.n-there');m.href=r.around.url;m.textContent=(r.around.browse_label||'See every hotel in '+n)+' →';
 }
 const more=q('.n-all');more.hidden=!r.in;if(r.in){more.href=r.in.url;more.textContent=all(r.in).textContent+' →'}
 box.hidden=false;box.classList.remove('waiting');
 showcase(r);
 const off=q('.n-rough');off.hidden=!rough&&!area;
 off.textContent=(area?'You are '+area+'. ':'')+(rough?'Your position is right to about '+away(me.accuracy)+(list.length?me.accuracy>500?', so we can’t say which hotel is closest. ':', so each distance can be off by that much. ':'. '):'')+(want.max&&list.some(h=>!h.from_price_kobo)?'Hotels without a price haven’t told us one. ':'');
 if(area){const by=make('small','Map: '+(r.location.sources?.join(', ')||'OpenStreetMap'));off.append(by)}
 if(!asked&&area)say('Your location: '+area+'.');
 if(asked){
  if(me.accuracy>20000){if(list.length)mapWhenSeen();return trouble('This device only knows roughly where you are, to within about '+away(me.accuracy)+'. For the hotels really near you, choose your area.')}
  say(area?'Your location: '+area+'.':'');
  el('nearest-title').focus({preventScroll:true});
  // the slides are what they came for: keep them in view, else go to the list
  const show=document.querySelector('.near-show.on');(show||box).scrollIntoView({block:show?'nearest':'start'});
 }
 if(list.length)mapWhenSeen();
}
// ---- the big picture: the hotels near them, one after the other (T112).
// Only hotels really near: measured ones within FAR, closest first, with how
// far each is; then ones of their area by address, with no distance at all.
const SHOW=8;
function showcase(r){
 const fig=document.querySelector('.near-show');if(!fig)return;
 const near=(r.hotels[0]?.m<=FAR?r.hotels:[]).slice(0,SHOW),seen=new Set(near.map(h=>h.url));
 const all=near.concat((r.around?.hotels||[]).filter(h=>!seen.has(h.url))).slice(0,SHOW);
 fig.querySelector('.n-slides')?.remove();clearTimeout(fig.timer);fig.timer=0;
 if(!all.length){fig.classList.remove('on');return}
 const wrap=make('div',null,'n-slides'),track=make('ul'),dots=make('p',null,'n-dots');
 wrap.setAttribute('role','region');wrap.setAttribute('aria-roledescription','carousel');
 wrap.setAttribute('aria-label',near.length?'Hotels near you':(r.area_aware?'Hotels around ':'Hotels in ')+r.around.name);
 all.forEach((h,i)=>{
  const li=make('li'),a=link('',h.url,'n-slide'),txt=make('span',null,'n-cap'),feats=make('span',null,'n-feats');
  li.setAttribute('aria-label',(i+1)+' of '+all.length);
  // without a photo of its own: the drawing the page had, never someone else's photo
  const m=make('img');m.src=!lite&&h.photo_big||h.photo||fig.querySelector('img').src;m.alt='';m.loading=i?'lazy':'eager';m.decoding='async';a.append(m);
  const has=h.book?[h.open?'Book online':'View rooms','From '+naira(h.from_price_kobo)+' a night']:(h.has||[]).slice(0,3);
  if(!has.length&&h.rooms)has.push(h.rooms);
  has.forEach(x=>feats.append(make('span',x)));
  txt.append(make('b',h.name),make('small',(h.m?farOf(h)+' away · ':'')+h.where),feats);
  if(h.featured)a.append(make('em','Featured'));
  a.append(txt);li.append(a);track.append(li);
  const dot=make('button');dot.type='button';dot.setAttribute('aria-label','Show '+h.name);dot.onclick=()=>{stop();go(i)};dots.append(dot);
 });
 const label=make('span',near.length?'Hotels near you':(r.area_aware?'Hotels around ':'Hotels in ')+r.around.name,'n-label');
 const prev=make('button','‹','n-prev'),next=make('button','›','n-next2');prev.type=next.type='button';prev.setAttribute('aria-label','Previous hotel');next.setAttribute('aria-label','Next hotel');
 wrap.append(track,label,dots);if(all.length>1)wrap.append(prev,next);else dots.hidden=true;
 fig.append(wrap);fig.classList.add('on');
 let at=0;
 const go=i=>{at=(i+all.length)%all.length;track.scrollTo({left:at*track.clientWidth,behavior:matchMedia('(prefers-reduced-motion: reduce)').matches?'auto':'smooth'})};
 const mark=()=>[...dots.children].forEach((d,i)=>d.setAttribute('aria-current',i===at?'true':'false'));
 track.onscroll=()=>{const i=Math.round(track.scrollLeft/Math.max(1,track.clientWidth));if(i!==at){at=i}mark()};
 let still=false;const stop=()=>{still=true;clearTimeout(fig.timer)};
 prev.onclick=()=>{stop();go(at-1)};next.onclick=()=>{stop();go(at+1)};
 for(const e of ['pointerdown','focusin','wheel'])wrap.addEventListener(e,stop,{passive:true});
 mark();
 // next by itself every few seconds, until they touch it; never when they asked for less motion
 const tick=()=>{fig.timer=setTimeout(()=>{if(still)return;if(!document.hidden)go(at+1);tick()},4500)};
 if(all.length>1&&!matchMedia('(prefers-reduced-motion: reduce)').matches)tick();
}
function sum(r){
 const p=box.querySelector('.n-sum'),b=box.querySelector('.n-next');
 const inside=r.within>=100?'':' within '+r.within+' km';
 p.textContent=(r.more||r.total>list.length?'The closest '+list.length+' of '+hotels(Math.max(r.total,list.length))+inside:hotels(list.length)+inside)+', '+(me.accuracy>30?'ordered from your estimated position. Distances are approximate.':'closest first. Distances are in a straight line; the road is longer.');
 b.hidden=!r.more;b.onclick=async()=>{
  b.setAttribute('aria-busy','true');
  try{
   const x=await ask(page+1);if(x.location_uncertain){forget();b.removeAttribute('aria-busy');return trouble('Please refresh your location before showing more hotels.')}
   const from=list.length,have=new Set(list.map(h=>h.url));page++;
   list.push(...x.hotels.filter(h=>!have.has(h.url)));
   const rows=list.slice(from).map((h,i)=>row(h,from+i));box.querySelector('.n-more').append(...rows);
   rows[0]?.querySelector('h2 a').focus({preventScroll:true});sum(x);view?.hotels(list);
  }catch{b.hidden=false;say('More hotels didn’t load. Check your connection and try again.')}
  b.removeAttribute('aria-busy');
 };
}
// A position right only to the street is no place to be led to: Google then
// looks for the hotel by its name.
const wayTo=h=>'https://www.google.com/maps/'+(h.roughly?'search/?api=1&query='+encodeURIComponent(h.name+', '+h.where+', Nigeria'):'dir/?api=1&destination='+h.lat+','+h.lng);
const farOf=h=>me.accuracy>500?'less than '+away(h.m+me.accuracy):(h.roughly||me.accuracy>30?'about ':'')+away(h.m);
function top(h){
 const q=s=>box.querySelector(s),card=q('.stay'),photo=q('.n-photo');
 if(h.slug)card.dataset.slug=h.slug;else delete card.dataset.slug;
 card.classList.toggle('only',!h.book);
 photo.hidden=!h.photo;photo.removeAttribute('srcset');
 if(h.photo){if(h.photo_big&&!lite){photo.srcset=h.photo+' 400w, '+h.photo_big+' 800w';photo.sizes='(max-width:700px) 200px, 480px'}photo.src=h.photo;photo.alt=h.name}
 q('.n-name').textContent=h.name;q('.n-place').textContent=h.where;
 q('.n-far').textContent=farOf(h).replace(/^[al]/,x=>x.toUpperCase())+' away in a straight line';q('.n-road').textContent='';
 if(h.book)q('.n-price').replaceChildren('From ',make('strong',naira(h.from_price_kobo)),' a night');
 else q('.n-price').textContent='You can’t book this one online yet.';
 q('.n-tag').hidden=!h.featured;q('.n-paused').hidden=!h.book||!!h.open;
 const go=q('.n-rooms');go.href=h.url;go.textContent=!h.book?'See details':h.open?'Check availability':'View rooms';go.classList.toggle('light',!h.book&&!!h.phone);
 q('.n-call').hidden=h.book||!h.phone;q('.n-call').href='tel:'+h.phone;
 q('.n-go').href=wayTo(h);
 q('.n-share').href=shared(h);
 for(const a of [q('.n-call'),q('.n-go')])if(h.book)delete a.dataset.g;else a.dataset.g=h.id;
}
// A hotel in the list: the same card as the server's (guide-card in guide.html).
function row(h,i){
 const li=make('li',null,'g-card'+(h.photo?' pic':''));if(i!==undefined)li.style.setProperty('--i',Math.min(i,8));const pic=make('span',null,'g-pic'),body=make('div',null,'g-in'),tags=make('p',null,'chips'),head=make('h2'),foot=make('p',null,'g-do');
 head.append(link(h.name,h.url));
 if(h.photo){const m=make('img');m.src=h.photo;m.width=400;m.height=300;m.alt='';m.loading='lazy';pic.append(m)}
 if(h.m)tags.append(make('span',farOf(h),'chip blue'));
 tags.append(make('span',!h.book?h.phone?'Call to book':'No online booking yet':h.open?'✓ Takes bookings':'Online booking is paused','chip'+(h.book?h.open?' ok':' paused':'')));
 if(h.featured)tags.append(make('span','Featured','chip'));
 body.append(tags,head,make('p',h.where,'at'));
 const has=h.book?['From '+naira(h.from_price_kobo)+' a night']:h.has?h.has.slice(0,3):h.rooms?[h.rooms]:[];
 if(has.length){const p=make('p',null,'g-has');p.append(...has.map(x=>make('span',x)));body.append(p)}
 const act=(kind,href,label)=>{const x=link('',href,'sq '+kind);x.setAttribute('aria-label',label+' '+h.name);if(!h.book)x.dataset.g=h.id;foot.append(x)};
 const go=make('span',!h.book?'View hotel':h.open?'Check availability':'View rooms','btn'+(h.book?'':' light'));go.setAttribute('aria-hidden','true');foot.append(go);
 if(h.phone)act('call','tel:'+h.phone,'Call');
 const tell=make('p',null,'n-do');
 if(h.lat){
  act('map',wayTo(h),'Directions to');
  const b=make('button','Show on the map','n-show');b.type='button';b.append(make('span',': '+h.name,'vh'));b.onclick=()=>{pick(i);box.querySelector('.nearest-map').scrollIntoView({block:'center',behavior:'smooth'})};tell.append(b);
 }else act('map','https://www.google.com/maps/search/?api=1&query='+encodeURIComponent(h.name+', '+h.where+', Nigeria'),'Look on Google Maps for');
 const w=link('Share on WhatsApp',shared(h),'n-show');w.setAttribute('aria-label','Share on WhatsApp: '+h.name);tell.append(w);
 body.append(tell,foot);li.append(pic,body);
 if(!h.book){Object.assign(li.dataset,{path:h.url,title:h.name,where:h.where});const b=make('button',null,'save');b.type='button';b.innerHTML='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20C6 16 3 12.5 3 9a4.5 4.5 0 0 1 9-1 4.5 4.5 0 0 1 9 1c0 3.5-3 7-9 11z"/></svg>';b.setAttribute('aria-label','Save '+h.name);li.append(b);hearts(li)}
 return li;
}

// ---- the map: fetched only once it is about to be seen
let watch;
function mapWhenSeen(){
 const node=box.querySelector('.nearest-map');node.hidden=false;watch?.disconnect();
 if(askMap(node,mapWhenSeen))return;
 watch=new IntersectionObserver(x=>{if(x.some(i=>i.isIntersecting)){watch.disconnect();draw()}},{rootMargin:'120px'});watch.observe(node);
}
function draw(){
 const shown=list,[a,b]=[[me.latitude,me.longitude],[list[0].lat,list[0].lng]];
 if(!window.L)squaresAhead(el('map'),a,b);
 return loadMap().then(()=>{
  if(shown!==list)return; // they looked again meanwhile
  if(!view){view=window.drawNear([me.latitude,me.longitude],me.accuracy,pick);view.hotels(list.map(h=>(h.away=farOf(h).replace('less than ','< '),h)))}
  return pick(chosen);
 }).catch(()=>{if(!window.L)box.querySelector('.nearest-map').hidden=true});
}
// One hotel of the list: its way on the map. The line is straight, and says
// so, until a routing server gives the real road.
async function pick(i){
 chosen=i;if(!view)return draw();
 const h=list[i],mine=view,line=view.to(i),note=box.querySelector('.n-trip');
 const straight=h.name+': '+farOf(h)+' in a straight line.';note.textContent=straight;
 if(box.dataset.routing!=='true'||me.accuracy>100||h.roughly)return;
 try{
  const res=await post('/api/route',{...at(),...(h.slug?{slug:h.slug}:{id:h.id})});if(!res.ok)return;
  const road=await res.json(),text=away(road.meters)+' by road, about '+Math.max(1,Math.round(road.seconds/60))+' min by car';
  if(mine!==view||chosen!==i)return;
  line(road.line);note.textContent=h.name+': '+text+'.';if(!i)box.querySelector('.n-road').textContent=text;
 }catch{}
}

near.onclick=()=>locate(true);
if(!home)return;
// Sent here by search or the directory a moment ago?
let sent;try{sent=JSON.parse(sessionStorage.getItem('here'));sessionStorage.removeItem('here')}catch{}
if(sent&&Date.now()-sent[3]<12e4){me={latitude:sent[0],longitude:sent[1],accuracy:sent[2],measuredAt:sent[3]};if(sent[4]?.has)want=sent[4];box.classList.add('waiting');box.hidden=false;asked=true;show();sharper();return}
const had=kept();
// Keep the default search available. On the home page only, refresh granted
// permission automatically; request undecided permission once per tab. A
// denied permission cannot be reopened by script: the visitor can try again
// after changing the browser setting. Never scroll on the automatic path.
permission().then(p=>{
 if(busy||asked)return;
 if(p?.state==='denied'){
  forget();remember(false);box.hidden=true;
  return say('Location is off. Allow it in your browser settings, or enter a town.');
 }
 if(had&&(!p||p.state==='granted')){
  me={latitude:had.p[0],longitude:had.p[1],accuracy:had.p[2],measuredAt:had.p[3]};if(had.want?.has)want=had.want;fill(had.r);
  if(p?.state==='granted')moved();
  return;
 }
 box.hidden=true;forget();remember(false);
 if(!window.isSecureContext||!navigator.geolocation)return;
 // Don't interrupt someone already entering a destination.
 if(document.querySelector('input[name=q]')?.value.trim())return;
 if(p?.state!=='granted'){
  try{
   if(sessionStorage.getItem('near-permission-requested'))return;
   sessionStorage.setItem('near-permission-requested','1');
  }catch{}
  say('Allow your browser to share your location to see nearby hotels, or enter a town.');
 }
 locate(false);
});
})();
// The saved home page (sw.js) was made for the other answer.
function forgetHome(){window.caches?.keys().then(all=>all.filter(k=>k.startsWith('allhotel-pages-')).forEach(k=>caches.open(k).then(c=>c.delete(location.origin+'/')))).catch(()=>{})}
// A yes or no, never the place: the server then leaves room for the nearest
// hotel, so the page doesn't jump when it comes.
function remember(yes){if(yes!==document.cookie.includes('near=1'))forgetHome();document.cookie='near='+(yes?1:'')+';path=/;samesite=lax;max-age='+(yes?15552e3:0)+(location.protocol==='https:'?';secure':'')}
