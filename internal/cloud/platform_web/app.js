const el=id=>document.getElementById(id);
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
document.addEventListener('click',e=>{if(menu?.open&&(!menu.contains(e.target)||e.target.closest('.menu-panel a')))menu.open=false;else if(location.hash==='#filters'&&!e.target.closest('.side,a'))location.hash='results'});
document.addEventListener('keydown',e=>{if(e.key!=='Escape')return;if(menu?.open){menu.open=false;menu.querySelector('summary').focus()}if(location.hash==='#filters')location.hash='results'});
// "More" opens the same menu; without this script it goes to the links at the foot.
el('more-tab')?.addEventListener('click',e=>{if(!menu)return;e.preventDefault();e.stopPropagation();menu.open=!menu.open;if(menu.open)menu.querySelector('.menu-panel a').focus()});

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
 if(a.dataset.g)navigator.sendBeacon?.('/api/directory/tap/'+a.dataset.g+'/'+(a.protocol==='tel:'?'called':'directions'));
 const card=a.closest('.stay'),web=/^https?:/.test(a.href),leaves=web&&a.href.split('#')[0]!==location.href.split('#')[0];
 if(leaves&&!navigator.onLine&&a.hostname!==location.hostname){e.preventDefault();offline();document.querySelector('.offbar').scrollIntoView({block:'center'});return}
 if(card?.dataset.slug&&a.dataset.tap)navigator.sendBeacon?.('/api/tap/'+card.dataset.slug+'/'+a.dataset.tap);
 if(leaves&&!a.target&&!e.ctrlKey&&!e.metaKey&&!e.shiftKey&&a.dataset.tap!=='directions'){document.body.classList.add('going');setTimeout(()=>document.body.classList.remove('going'),8000)}
});

// ---- the map: loaded only when someone is about to look at it
let mapReady;
function loadMap(){
 return mapReady||=new Promise((ok,no)=>{
  const {base,own}=el('map').dataset,css=document.createElement('link'),s=document.createElement('script');
  let left=2;const one=()=>--left||ok(),failed=()=>{mapReady=null;no()};
  css.rel='stylesheet';css.href=base+'leaflet.css';css.onload=one;css.onerror=failed;
  s.src=base+(own?'map-own.js':'map-outside.js');s.onload=one;s.onerror=failed;
  document.head.append(css,s);
 });
}
// Ask for the map's squares before its code is here: the same zoom and centre
// that Leaflet will choose in drawTrip, so each is then ready in the browser.
function squaresAhead(box,a,b){
 const {own,bounds,zoom}=box.dataset;if(!own)return;
 const [w,s,e,n]=bounds.split(',').map(Number);
 if([a,b].some(p=>p[0]<s||p[0]>n||p[1]<w||p[1]>e))return;
 const at=([lat,lng])=>[(lng+180)/360,.5-Math.asinh(Math.tan(lat*Math.PI/180))/Math.PI/2],p=at(a),q=at(b);
 const W=box.clientWidth,H=box.clientHeight,[px,py]=tripPad;
 const z=Math.min(tripZoom,Math.floor(Math.log2(Math.min((W-2*px)/256/Math.abs(p[0]-q[0]),(H-2*py)/256/Math.abs(p[1]-q[1])))));
 if(!(z>=5))return;
 const d=Math.min(z-1,+zoom),size=256*2**z/2**d,span=(i,len)=>{const c=(p[i]+q[i])/2*256*2**z;return [Math.floor((c-len/2)/size),Math.floor((c+len/2)/size)]};
 const [x0,x1]=span(0,W),[y0,y1]=span(1,H);
 for(let x=x0;x<=x1;x++)for(let y=y0;y<=y1;y++)fetch(own+d+'/'+x+'/'+y).catch(()=>{});
}
const tripPad=[36,44],tripZoom=15;
const whenIdle=f=>{const go=()=>(window.requestIdleCallback||setTimeout)(f);document.readyState==='complete'?go():addEventListener('load',go)};
// Trackers the admin has set, if any: last of all, and never before a yes.
if(document.body.dataset.ads)whenIdle(()=>{const s=document.createElement('script');s.src=document.body.dataset.adsFile;document.head.append(s)});
const toggle=el('toggle');
if(toggle){
 const show=on=>{el('maps').classList.toggle('open',on);toggle.setAttribute('aria-expanded',on);toggle.textContent=on?'Hide map':'Show map';
  if(on)loadMap().then(()=>window.sizeMap?.()).catch(()=>el('hint').textContent='The map didn’t load. The list still works.')};
 toggle.onclick=()=>show(toggle.getAttribute('aria-expanded')!=='true');
}

// ---- Use my location
const near=el('near'),hint=el('hint');
function locate(tapped){
 if(near.getAttribute('aria-busy'))return;
 const here='here' in near.dataset;
 if(here&&tapped&&('many' in near.dataset||document.querySelector('.cards')))loadMap().catch(()=>{}); // while the phone finds itself
 const words=near.lastChild.textContent;
 const done=msg=>{near.removeAttribute('aria-busy');near.lastChild.textContent=words;if(msg!==undefined)hint.textContent=msg};
 const fail=e=>{if(el('nearest'))el('nearest').hidden=true;if(e?.code===1)remember(false);done(e?.code===1?'Location is off for this site. Type a city or area above instead, or allow location in your browser settings.':'We couldn’t find where you are. Try again, or type a city or area above.')};
 if(!navigator.geolocation)return fail();
 near.setAttribute('aria-busy','true');near.lastChild.textContent='Finding you…';
 position(tapped).then(({coords:c})=>{
  if(here)remember(true);
  const rough='/find?lat='+c.latitude.toFixed(2)+'&lng='+c.longitude.toFixed(2);
  if(near.dataset.go)return location.assign(rough);
  closest([c.latitude,c.longitude],rough,tapped).then(done,()=>{el('nearest').hidden=true;done(navigator.onLine?'We couldn’t load hotels just now. Try again in a moment.':'You’re offline. Connect to find hotels near you.')});
 },fail);
}
// After a tap, take the phone's quick answer when it is good enough to say
// which hotel is closest, and wait for GPS only when it isn't.
function position(tapped){
 return new Promise((ok,no)=>{
  const ask=(yes,not,exact)=>navigator.geolocation.getCurrentPosition(yes,not,{enableHighAccuracy:exact,timeout:12000,maximumAge:120000});
  if(!tapped)return ask(ok,no,false);
  let rough,gone;
  ask(p=>{if(p.coords.accuracy<=300||gone)ok(p);else rough=p},()=>{},false);
  ask(ok,e=>{gone=true;if(rough)ok(rough);else if(e.code===1)no(e);else setTimeout(no,1500,e)},true);
 });
}
// The saved home page (sw.js) was made for the other answer.
const forgetHome=()=>window.caches?.keys().then(all=>all.filter(k=>k.startsWith('allhotel-pages-')).forEach(k=>caches.open(k).then(c=>c.delete(location.origin+'/')))).catch(()=>{});
// A yes or no, never the place: the server then leaves room for the nearest
// hotel, so the page doesn't jump when it comes.
const remember=yes=>{if(yes!==document.cookie.includes('near=1'))forgetHome();document.cookie='near='+(yes?1:'')+';path=/;samesite=lax;max-age='+(yes?15552e3:0)+(location.protocol==='https:'?';secure':'')};
const away=m=>m<950?Math.max(10,Math.round(m/10)*10)+' m':(m/1000).toFixed(1)+' km';
const post=(url,v)=>fetch(url,{method:'POST',body:new URLSearchParams(v)});
// A listed hotel's card, the same as the server's (guide-card in guide.html):
// the directory's lists and "near me" use the same one.
function guideRow(h){
 const make=(tag,text,cls)=>{const n=document.createElement(tag);if(text)n.textContent=text;if(cls)n.className=cls;return n};
 const li=make('li',null,'g-card'+(h.photo?' pic':'')),pic=make('span',null,'g-pic'),body=make('div',null,'g-in'),tags=make('p',null,'chips'),head=make('h2'),a=make('a',h.name),foot=make('p',null,'g-do');
 a.href=h.url;head.append(a);
 if(h.photo){const i=make('img');i.src=h.photo;i.width=400;i.height=300;i.alt='';i.loading='lazy';pic.append(i)}
 tags.append(make('span',h.book?'✓ Takes bookings':'Directory listing','chip'+(h.book?' ok':'')));if(h.km)tags.append(make('span',h.km+' km','chip blue'));
 body.append(tags,head,make('p',h.where,'at'));
 const has=h.has?h.has.slice(0,3):h.rooms?[h.rooms]:[];
 if(has.length){const p=make('p',null,'g-has');p.append(...has.map(x=>make('span',x)));body.append(p)}
 const act=(kind,href,label)=>{const x=make('a',null,'sq '+kind);x.href=href;x.setAttribute('aria-label',label+' '+h.name);if(h.id&&!h.book)x.dataset.g=h.id;foot.append(x)};
 const go=make('span',h.book?'Check availability':'View hotel','btn'+(h.book?'':' light'));go.setAttribute('aria-hidden','true');foot.append(go);
 if(h.phone)act('call','tel:'+h.phone,'Call');
 if(h.lat)act('map','https://www.google.com/maps/dir/?api=1&destination='+h.lat+','+h.lng,'Directions to');
 body.append(foot);li.append(pic,body);
 if(!h.book){Object.assign(li.dataset,{path:h.url,title:h.name,where:h.where});const b=make('button',null,'save');b.type='button';b.innerHTML='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20C6 16 3 12.5 3 9a4.5 4.5 0 0 1 9-1 4.5 4.5 0 0 1 9 1c0 3.5-3 7-9 11z"/></svg>';b.setAttribute('aria-label','Save '+h.name);li.append(b);hearts(li)}
 return li;
}
// "See all 1,006 hotels in Lagos", for the state someone is in.
const seeAll=p=>Object.assign(document.createElement('a'),{href:p.url,textContent:'See '+(p.n===1?'the hotel':'all '+p.n.toLocaleString('en-NG')+' hotels')+' in '+p.name});
// The exact position is sent in the body, used for this answer and kept only
// in this page's memory.
async function closest(me,rough,tapped){
 const at={lat:me[0].toFixed(5),lng:me[1].toFixed(5)},res=await post('/api/nearest',at);
 if(!res.ok)throw Error();
 const box=el('nearest');
 if(res.status===204){box.hidden=true;return 'many' in near.dataset?'We have no checked hotel position near you yet. Search above, or choose a state below.':'No hotels are listed yet. Please check back soon.'}
 const h=await res.json(),q=s=>box.querySelector(s),card=q('.stay');
 if(!h.name){box.hidden=true;hint.replaceChildren('We haven’t checked exact map positions near you yet. ',seeAll(h.in));return}
 card.dataset.slug=h.slug;card.classList.toggle('only',!!h.guide);
 const photo=q('.n-photo');photo.hidden=!h.cover;if(h.cover_big){photo.srcset=h.cover+' 400w, '+h.cover_big+' 800w';photo.sizes='(max-width:700px) 200px, 480px'}if(h.cover)photo.src=h.cover;photo.alt=h.name;
 q('.n-name').textContent=h.name;q('.n-place').textContent=h.guide?h.where:h.area+', '+h.city;
 q('.n-far').textContent=away(h.distance_km*1000)+' away in a straight line';
 if(h.guide)q('.n-price').textContent='Directory only: online booking not available.';
 else q('.n-price').replaceChildren('From ',Object.assign(document.createElement('strong'),{textContent:'₦'+Math.floor(h.from_price_kobo/100).toLocaleString('en-NG')}),' a night');
 q('.n-tag').hidden=!h.featured;q('.n-paused').hidden=h.guide||h.booking_open;
 q('.n-rooms').href=h.link+(h.guide?'':'?from=directory');q('.n-rooms').textContent=h.guide?'See details':'View rooms';q('.n-rooms').classList.toggle('light',!!(h.guide&&h.phone));
 q('.n-call').hidden=!(h.guide&&h.phone);q('.n-call').href='tel:'+h.phone;
 for(const a of [q('.n-call'),q('.n-go')])if(h.guide)a.dataset.g=h.id;else delete a.dataset.g;
 q('.n-more')?.replaceChildren(...(h.more||[]).map(guideRow));
 q('.n-go').href='https://www.google.com/maps/dir/?api=1&destination='+h.lat+','+h.lng;
 q('.n-all').href=h.in?h.in.url:rough;if(h.in)q('.n-all').textContent=seeAll(h.in).textContent+' →';
 box.hidden=false;box.classList.remove('waiting');
 if(tapped){el('nearest-title').focus({preventScroll:true});box.scrollIntoView({block:'start'})}
 squaresAhead(el('map'),me,[h.lat,h.lng]);
 loadMap().then(async()=>{
  const line=window.drawTrip(me,h);
  if(box.dataset.routing!=='true'||h.guide)return;
  const r=await post('/api/route',{...at,slug:h.slug});if(!r.ok)return;
  const road=await r.json();line(road.line);
  q('.n-far').textContent=away(road.meters)+' by road, about '+Math.max(1,Math.round(road.seconds/60))+' min by car';
 }).catch(()=>{if(!window.L)q('.nearest-map').hidden=true});
 return tapped?'':undefined; // keep the words when nobody tapped, so nothing moves
}
if(near){
 near.onclick=()=>locate(true);
 if('here' in near.dataset&&!navigator.permissions)el('nearest').hidden=true;
 else if('here' in near.dataset)navigator.permissions.query({name:'geolocation'}).then(p=>{
  if(p.state!=='granted'){el('nearest').hidden=true;remember(false);return}
  el('nearest').classList.add('waiting');el('nearest').hidden=false;locate(false);
 }).catch(()=>{el('nearest').hidden=true});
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
const keepable=path=>/^\/(h\/[a-z0-9-]+\/|find\?q=|directory\/hotel\/\d+\/[a-z0-9-]*$)/.test(path);
function paint(k){
 const box=el(k);if(!box)return;
 box.replaceChildren();
 for(const item of readList(k)){
  if(!keepable(item.path))continue;
  const row=document.createElement('article'),a=document.createElement('a');
  row.className='kept';a.href=item.path;a.append(Object.assign(document.createElement('span'),{textContent:item.title}));if(item.where)a.append(Object.assign(document.createElement('small'),{textContent:item.where}));row.append(a);box.append(row);
  const del=document.createElement('button');del.className='light';del.textContent='Remove';del.setAttribute('aria-label','Remove '+item.title);
  del.onclick=()=>{saveList(k,readList(k).filter(x=>x.path!==item.path));paint(k)};row.append(del);
 }
 if(!box.childElementCount)box.textContent=box.dataset.empty||'Nothing here yet.';
}
const term=new URLSearchParams(location.search).get('q')?.trim();
if(term&&location.pathname==='/find')saveList('recent',[{title:term,path:'/find?q='+encodeURIComponent(term)},...readList('recent').filter(x=>x.title!==term)].slice(0,8));
paint('saved');paint('recent');
// Hotels opened lately: from a card, or from a listed hotel's own page.
const look=h=>saveList('seen',[h,...readList('seen').filter(x=>x.path!==h.path)].slice(0,8));
if(el('seen-here')){const {path,title,where}=el('seen-here').dataset;look({path,title,where})}
paint('seen');
const again=el('again'),lately=again?readList('seen').filter(x=>keepable(x.path)).slice(0,4):[];
if(lately.length){
 again.querySelector('ul').append(...lately.map(h=>{const li=document.createElement('li'),a=document.createElement('a');a.href=h.path;a.append(Object.assign(document.createElement('b'),{textContent:h.title}),Object.assign(document.createElement('span'),{textContent:h.where||''}));li.append(a);return li}));
 again.hidden=false;
}
// The lists a phone keeps hold names only. Their photos are asked for now, so a
// photo taken off the site is gone here too.
(async()=>{
 const rows=[...document.querySelectorAll('#saved .kept>a,#seen .kept>a,#again li>a')].map(a=>[a,/^\/directory\/hotel\/(\d+)\//.exec(a.getAttribute('href'))?.[1]]).filter(x=>x[1]);
 if(!rows.length)return;
 try{
  const res=await fetch('/api/directory/covers?ids='+[...new Set(rows.map(x=>x[1]))].slice(0,50).join(','));if(!res.ok)return;
  const have=await res.json();
  for(const [a,id] of rows)if(have[id]){const i=document.createElement('img');i.src=have[id];i.width=72;i.height=54;i.alt='';i.loading='lazy';i.className='mini';a.classList.add('pic');a.prepend(i)}
 }catch{}
})();
function hearts(node){
 const btn=node.querySelector('.save');if(!btn)return;
 const path=node.dataset.path||node.dataset.url,title=node.dataset.title||node.querySelector('h3').textContent,where=node.dataset.where||node.querySelector('.where')?.firstChild.textContent.split(' · ')[0]||'';
 const on=()=>readList('saved').some(x=>x.path===path);
 const label=()=>btn.setAttribute('aria-pressed',on());label();btn.hidden=false;
 btn.onclick=()=>{saveList('saved',on()?readList('saved').filter(x=>x.path!==path):[{title,path,where},...readList('saved')]);label()};
 node.querySelectorAll('a[data-tap=card]').forEach(a=>a.addEventListener('click',()=>look({title,path,where})));
}
document.querySelectorAll('.cards .stay,.g-card,#seen-here').forEach(hearts);
document.querySelectorAll('.cards .stay').forEach(node=>{
 const share=node.querySelector('.share'),url=node.dataset.link,title=node.querySelector('h3').textContent;
 if(navigator.share)share.onclick=e=>{e.preventDefault();navigator.share({title,url}).catch(()=>{})};
});

// ---- suggestions while typing: places, then hotels. Enter still searches.
document.querySelectorAll('input[data-suggest]').forEach((box,n)=>{
 const form=box.form,list=document.createElement('ul');let timer,asked=0,at=-1;
 list.className='sug';list.id='sug-'+n;list.setAttribute('role','listbox');list.setAttribute('aria-label','Suggestions');
 for(const [k,v] of [['role','combobox'],['aria-autocomplete','list'],['aria-expanded','false'],['aria-controls',list.id]])box.setAttribute(k,v);
 const shut=()=>{asked++;clearTimeout(timer);list.remove();at=-1;box.setAttribute('aria-expanded','false');box.removeAttribute('aria-activedescendant')};
 const mark=i=>{const all=[...list.querySelectorAll('a')];at=(i+all.length+1)%(all.length+1);if(at===all.length)at=-1;all.forEach((a,j)=>a.setAttribute('aria-selected',j===at));
  if(at<0)box.removeAttribute('aria-activedescendant');else{box.setAttribute('aria-activedescendant',all[at].id);all[at].scrollIntoView({block:'nearest'})}};
 box.addEventListener('input',()=>{
  clearTimeout(timer);const q=box.value.trim();if(q.length<2)return shut();
  timer=setTimeout(async()=>{
   const me=++asked;
   try{
    const res=await fetch('/api/suggest?q='+encodeURIComponent(q.toLowerCase()));if(!res.ok||me!==asked)return;
    const found=await res.json();if(me!==asked)return;if(!found.length)return shut();
    list.replaceChildren(...found.map((s,i)=>{
     const li=document.createElement('li'),a=document.createElement('a'),b=document.createElement('b'),w=document.createElement('span');
     li.setAttribute('role','none');a.setAttribute('role','option');a.setAttribute('aria-selected','false');a.id=list.id+'-'+i;a.tabIndex=-1;a.href=s.url;b.textContent=s.name;w.textContent=(s.where||'')+(s.kind==='book'?' · Book online':'');a.append(b,w);li.append(a);return li}));
    at=-1;form.append(list);box.setAttribute('aria-expanded','true');
   }catch{}
  },160);
 });
 box.addEventListener('keydown',e=>{
  if(e.key==='Escape'&&list.isConnected){e.preventDefault();shut()}
  else if((e.key==='ArrowDown'||e.key==='ArrowUp')&&list.isConnected){e.preventDefault();mark(e.key==='ArrowDown'?at+1:at<0?list.childElementCount-1:at-1)}
  else if(e.key==='Enter'&&at>=0){e.preventDefault();list.querySelectorAll('a')[at].click()}
 });
 form.addEventListener('submit',shut);
 document.addEventListener('click',e=>{if(!form.contains(e.target))shut()});
 box.addEventListener('blur',()=>setTimeout(()=>{if(!form.contains(document.activeElement))shut()},200));
});
