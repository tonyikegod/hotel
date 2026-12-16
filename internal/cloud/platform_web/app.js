const el=id=>document.getElementById(id);
const wide=matchMedia('(min-width:861px)');
// The offline helper waits until the page is usable.
if('serviceWorker' in navigator)addEventListener('load',()=>navigator.serviceWorker.register('/sw.js').catch(()=>{}));
document.addEventListener('touchstart',()=>{},{passive:true}); // iPhones show pressed buttons only with this

let promptInstall;
const install=el('install');
if(install){
 addEventListener('beforeinstallprompt',e=>{e.preventDefault();promptInstall=e;install.hidden=false});
 if(/iPhone|iPad|iPod/.test(navigator.userAgent)&&!navigator.standalone)install.hidden=false;
 install.onclick=async()=>{if(!promptInstall)return alert('Tap Share → Add to Home Screen');await promptInstall.prompt();install.hidden=true;promptInstall=null};
}
const menu=document.querySelector('.menu');
document.addEventListener('click',e=>{if(menu?.open&&(!menu.contains(e.target)||e.target.closest('.menu-panel a')))menu.open=false});
document.addEventListener('keydown',e=>{if(e.key==='Escape'&&menu?.open){menu.open=false;menu.querySelector('summary').focus()}});

// ---- show work in progress, and send each form once
const sent=new Map();
document.addEventListener('submit',e=>{
 if(sent.has(e.target)){e.preventDefault();return}
 const b=e.submitter,buttons=[...e.target.querySelectorAll('button')].filter(x=>!x.disabled);
 sent.set(e.target,[b,buttons]);b?.setAttribute('aria-busy','true');
 setTimeout(()=>{if(e.defaultPrevented)return rest();buttons.forEach(x=>x.disabled=true)}); // after the form has been read
 setTimeout(rest,20000); // a lost connection: let them try again
});
function rest(){
 for(const [b,buttons] of sent.values()){b?.removeAttribute('aria-busy');buttons.forEach(x=>x.disabled=false)}
 sent.clear();document.body.classList.remove('going');
}
addEventListener('pageshow',rest);

// ---- offline
function bar(text){
 let b=document.querySelector('.offbar');
 if(!b){b=document.createElement('p');b.className='offbar';b.setAttribute('role','status');document.querySelector('main')?.prepend(b)}
 b.textContent=text;
}
const offline=()=>bar('You’re offline. Connect to the internet to see rooms, prices and directions.');
if(!navigator.onLine&&!document.querySelector('.offbar'))offline();
addEventListener('offline',offline);
// Never reload by itself: a weak signal comes and goes while people are tapping.
addEventListener('online',()=>{
 const b=document.querySelector('.offbar');if(!b)return;
 if(!b.matches('[data-saved]'))return b.remove();
 const a=document.createElement('a');a.href=location.pathname+location.search;a.textContent='Show today’s prices';
 b.replaceChildren('You’re back online. ',a);
});

document.addEventListener('click',e=>{
 const a=e.target.closest('a[href]');if(!a||e.defaultPrevented)return;
 const card=a.closest('.stay'),web=/^https?:/.test(a.href),leaves=web&&a.href.split('#')[0]!==location.href.split('#')[0];
 if(leaves&&!navigator.onLine&&a.hostname!==location.hostname){e.preventDefault();offline();document.querySelector('.offbar').scrollIntoView({block:'center'});return}
 if(card?.dataset.slug&&a.dataset.tap)navigator.sendBeacon?.('/api/tap/'+card.dataset.slug+'/'+a.dataset.tap);
 if(leaves&&!a.target&&!e.ctrlKey&&!e.metaKey&&!e.shiftKey&&a.dataset.tap!=='directions'){document.body.classList.add('going');setTimeout(()=>document.body.classList.remove('going'),8000)}
});

// ---- the map: loaded only when someone is about to look at it
let mapReady;
function loadMap(){
 return mapReady||=new Promise((ok,no)=>{
  const base=el('map').dataset.base,css=document.createElement('link');
  css.rel='stylesheet';css.href=base+'leaflet.css';document.head.append(css);
  const add=(file,next,failed=()=>{mapReady=null;no()})=>{const s=document.createElement('script');s.src=base+file;s.onload=next;s.onerror=failed;document.head.append(s)};
  // Without the drawing library map.js shows the outside map instead.
  const last=()=>add('map.js',ok);
  add('leaflet.js',()=>el('map').dataset.own?add('protomaps-leaflet.js',last,last):last());
 });
}
const whenIdle=f=>{const go=()=>(window.requestIdleCallback||setTimeout)(f);document.readyState==='complete'?go():addEventListener('load',go)};
const toggle=el('toggle');
if(toggle){
 const show=on=>{el('maps').classList.toggle('open',on);toggle.setAttribute('aria-expanded',on);toggle.textContent=on?'Hide map':'Show map';
  if(on)loadMap().then(()=>window.sizeMap?.()).catch(()=>el('hint').textContent='The map didn’t load. The list still works.')};
 toggle.onclick=()=>show(toggle.getAttribute('aria-expanded')!=='true');
 if(wide.matches)whenIdle(()=>show(true));
}

// ---- Use my location
const near=el('near'),hint=el('hint');
function locate(tapped){
 if(near.getAttribute('aria-busy'))return;
 const words=near.lastChild.textContent;
 const done=msg=>{near.removeAttribute('aria-busy');near.lastChild.textContent=words;if(msg!==undefined)hint.textContent=msg};
 const fail=e=>{if(el('nearest'))el('nearest').hidden=true;done(e?.code===1?'Location is off for this site. Type a city or area above instead, or allow location in your browser settings.':'We couldn’t find where you are. Try again, or type a city or area above.')};
 if(!navigator.geolocation)return fail();
 near.setAttribute('aria-busy','true');near.lastChild.textContent='Finding you…';
 navigator.geolocation.getCurrentPosition(({coords:c})=>{
  const rough='/find?lat='+c.latitude.toFixed(2)+'&lng='+c.longitude.toFixed(2);
  if(near.dataset.go)return location.assign(rough);
  closest([c.latitude,c.longitude],rough,tapped).then(done,()=>{el('nearest').hidden=true;done(navigator.onLine?'We couldn’t load hotels just now. Try again in a moment.':'You’re offline. Connect to find hotels near you.')});
 },fail,{enableHighAccuracy:!!tapped,timeout:12000,maximumAge:120000});
}
const away=m=>m<950?Math.max(10,Math.round(m/10)*10)+' m':(m/1000).toFixed(1)+' km';
const post=(url,v)=>fetch(url,{method:'POST',body:new URLSearchParams(v)});
// The exact position is sent in the body, used for this answer and kept only
// in this page's memory.
async function closest(me,rough,tapped){
 const at={lat:me[0].toFixed(5),lng:me[1].toFixed(5)},res=await post('/api/nearest',at);
 if(!res.ok)throw Error();
 const box=el('nearest');
 if(res.status===204){box.hidden=true;return 'No hotels are listed yet. Please check back soon.'}
 const h=await res.json(),q=s=>box.querySelector(s),card=q('.stay');
 card.dataset.slug=h.slug;
 const photo=q('.n-photo');photo.srcset=h.cover+' 400w, '+h.cover_big+' 800w';photo.sizes='(max-width:700px) 200px, 480px';photo.src=h.cover;photo.alt=h.name+', '+h.area+', '+h.city;
 q('.n-name').textContent=h.name;q('.n-place').textContent=h.area+', '+h.city;
 q('.n-far').textContent=away(h.distance_km*1000)+' away in a straight line';
 q('.n-price').replaceChildren('From ',Object.assign(document.createElement('strong'),{textContent:'₦'+Math.floor(h.from_price_kobo/100).toLocaleString('en-NG')}),' a night');
 q('.n-tag').hidden=!h.featured;q('.n-paused').hidden=h.booking_open;
 q('.n-rooms').href=h.link+'?from=directory';
 q('.n-go').href='https://www.google.com/maps/dir/?api=1&destination='+h.lat+','+h.lng;
 q('.n-all').href=rough;
 box.hidden=false;box.classList.remove('waiting');
 if(tapped){el('nearest-title').focus({preventScroll:true});box.scrollIntoView({block:'start'})}
 const draw=()=>loadMap().then(async()=>{
  const line=window.drawTrip(me,h);
  if(box.dataset.routing!=='true')return;
  const r=await post('/api/route',{...at,slug:h.slug});if(!r.ok)return;
  const road=await r.json();line(road.line);
  q('.n-far').textContent=away(road.meters)+' by road, about '+Math.max(1,Math.round(road.seconds/60))+' min by car';
 }).catch(()=>{if(!window.L)q('.nearest-map').hidden=true});
 whenIdle(()=>{const see=new IntersectionObserver(x=>{if(x.some(i=>i.isIntersecting)){see.disconnect();draw()}},{rootMargin:'300px'});see.observe(q('.nearest-map'))});
 return '';
}
if(near){
 near.onclick=()=>locate(true);
 if('here' in near.dataset&&navigator.permissions)navigator.permissions.query({name:'geolocation'}).then(p=>{
  if(p.state!=='granted')return;
  el('nearest').classList.add('waiting');el('nearest').hidden=false;locate(false);
 }).catch(()=>{});
}

// ---- sign-up
let slugTimer,nameTimer,slugTyped=!!el('slug')?.value;
const brand=()=>el('available')?.dataset.brand||'';
const address=s=>{const box=el('address');if(box)box.textContent=(s||'yourhotel')+'.'+brand()};
el('slug')?.addEventListener('input',e=>{
 slugTyped=true;clearTimeout(slugTimer);const value=e.target.value;address(value);
 slugTimer=setTimeout(async()=>{
 try{const r=await fetch('/signup/available?slug='+encodeURIComponent(value));
 if(e.target.value===value)el('available').textContent=await r.json()?'✓ This address is free':'This address is taken or not allowed. Use 3 or more letters and numbers, no spaces.'}catch{}
 },350);
});
// T65: the web address follows the hotel's name ("First Hotel" → firsthotel)
// until the owner types their own.
el('hotelname')?.addEventListener('input',e=>{
 if(slugTyped)return;
 clearTimeout(nameTimer);const value=e.target.value;
 nameTimer=setTimeout(async()=>{
 try{const r=await(await fetch('/signup/suggest?name='+encodeURIComponent(value))).json();
 if(!slugTyped&&e.target.value===value&&r.slug){el('slug').value=r.slug;address(r.slug);el('available').textContent='✓ This address is free'}}catch{}
 },350);
});
// Remember only that a sign-up was started, so the home page can say "Continue".
try{
 const step=document.querySelector('.wizard')?.dataset.signup;
 if(step>2)localStorage.setItem('listing',Date.now());
 if(document.querySelector('[data-listed]'))localStorage.removeItem('listing');
 if(el('start')&&Date.now()-localStorage.getItem('listing')<864e5*30)el('start').textContent='Continue listing your hotel';
}catch{}

// ---- saved hotels and recent searches, on this device only
function readList(k){try{return JSON.parse(localStorage.getItem(k)||'[]')}catch{return []}}
function saveList(k,v){try{localStorage.setItem(k,JSON.stringify(v.slice(0,50)))}catch{}}
function paint(k){
 const box=el(k);if(!box)return;
 box.replaceChildren();
 for(const item of readList(k)){
  if(!/^\/(h\/[a-z0-9-]+\/|find\?q=)/.test(item.path))continue;
  const row=document.createElement('article'),a=document.createElement('a');
  row.className='kept';a.href=item.path;a.textContent=item.title;row.append(a);box.append(row);
  const del=document.createElement('button');del.className='light';del.textContent='Remove';del.setAttribute('aria-label','Remove '+item.title);
  del.onclick=()=>{saveList(k,readList(k).filter(x=>x.path!==item.path));paint(k)};row.append(del);
 }
 if(!box.childElementCount)box.textContent=box.dataset.empty||'Nothing here yet.';
}
const term=new URLSearchParams(location.search).get('q')?.trim();
if(term&&location.pathname==='/find')saveList('recent',[{title:term,path:'/find?q='+encodeURIComponent(term)},...readList('recent').filter(x=>x.title!==term)].slice(0,8));
paint('saved');paint('recent');
document.querySelectorAll('.cards .stay').forEach(node=>{
 const btn=node.querySelector('.save'),share=node.querySelector('.share'),path=node.dataset.url,url=node.dataset.link,title=node.querySelector('h3').textContent;
 const on=()=>readList('saved').some(x=>x.path===path);
 const label=()=>btn.setAttribute('aria-pressed',on());label();btn.hidden=false;
 btn.onclick=()=>{saveList('saved',on()?readList('saved').filter(x=>x.path!==path):[{title,path},...readList('saved')]);label()};
 if(navigator.share)share.onclick=e=>{e.preventDefault();navigator.share({title,url}).catch(()=>{})};
});
