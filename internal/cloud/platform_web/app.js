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
// A guide prints with every picture on it: those further down load first (T158).
const paper=document.querySelector('[data-print]');
if(paper){paper.hidden=false;paper.onclick=async()=>{const pics=[...document.querySelectorAll('.hb-shot')];pics.forEach(i=>i.loading='eager');await Promise.race([Promise.all(pics.map(i=>i.decode().catch(()=>{}))),new Promise(r=>setTimeout(r,8000))]);print()}}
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
// A place on the flat map of the world, from 0 to 1 each way.
const flat=(lat,lng)=>[(lng+180)/360,.5-Math.asinh(Math.tan(lat*Math.PI/180))/Math.PI/2];
// Ask for the map's squares before its code is here: with the zoom and centre
// that Leaflet will use, each is then ready in the browser.
function squaresAt(box,z,c){
 const {own,zoom}=box.dataset,d=Math.min(z-1,+zoom),size=256*2**z/2**d,span=(i,len)=>[-1,1].map(k=>Math.floor((c[i]*256*2**z+k*len/2)/size));
 if(!own||d<0)return;
 const [x0,x1]=span(0,box.clientWidth),[y0,y1]=span(1,box.clientHeight);
 for(let x=x0;x<=x1;x++)for(let y=y0;y<=y1;y++)fetch(own+d+'/'+x+'/'+y).catch(()=>{});
}
// The view that drawNear will choose for two places.
function squaresAhead(box,a,b){
 if(!box.dataset.own)return;
 const [w,s,e,n]=box.dataset.bounds.split(',').map(Number);
 if([a,b].some(p=>p[0]<s||p[0]>n||p[1]<w||p[1]>e))return;
 const p=flat(...a),q=flat(...b),[px,py]=tripPad;
 const z=Math.min(tripZoom,Math.floor(Math.log2(Math.min((box.clientWidth-2*px)/256/Math.abs(p[0]-q[0]),(box.clientHeight-2*py)/256/Math.abs(p[1]-q[1])))));
 if(z>=5)squaresAt(box,z,[(p[0]+q[0])/2,(p[1]+q[1])/2]);
}
const tripPad=[64,52],tripZoom=15;
const whenIdle=f=>{const go=()=>(window.requestIdleCallback||setTimeout)(f);document.readyState==='complete'?go():addEventListener('load',go)};
// Trackers the admin has set, if any: last of all, and never before a yes.
if(document.body.dataset.ads)whenIdle(()=>{const s=document.createElement('script');s.src=document.body.dataset.adsFile;document.head.append(s)});
const toggle=el('toggle');
if(toggle){
 const show=on=>{el('maps').classList.toggle('open',on);toggle.setAttribute('aria-expanded',on);toggle.textContent=on?'Hide map':'Show map';
  if(on)loadMap().then(()=>window.sizeMap?.()).catch(()=>el('hint').textContent='The map didn’t load. The list still works.')};
 toggle.onclick=()=>show(toggle.getAttribute('aria-expanded')!=='true');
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
// until the owner types their own. T119: a few shorter free ones to pick.
const pickSlug=v=>{const f=el('slug');f.value=v;slugTyped=true;address(v);el('available').textContent='✓ This address is free';
 document.querySelectorAll('#slug-options button').forEach(b=>b.setAttribute('aria-pressed',b.textContent===v))};
const slugChoices=list=>{const box=el('slug-options');if(!box)return;box.replaceChildren();
 for(const v of list||[]){const b=document.createElement('button');b.type='button';b.textContent=v;b.setAttribute('aria-pressed',el('slug').value===v);b.onclick=()=>pickSlug(v);box.append(b)}
 box.hidden=!box.children.length};
const nameChanged=async value=>{
 try{const r=await(await fetch('/signup/suggest?name='+encodeURIComponent(value))).json();
 if(el('hotelname').value!==value)return;
 if(!slugTyped&&r.slug){el('slug').value=r.slug;address(r.slug);el('available').textContent='✓ This address is free'}
 slugChoices(r.options)}catch{}};
el('hotelname')?.addEventListener('input',e=>{clearTimeout(nameTimer);const value=e.target.value;nameTimer=setTimeout(()=>nameChanged(value),350)});
if(el('hotelname')?.value)nameChanged(el('hotelname').value);
// T121: a photo is made smaller on the phone before it is sent: at most
// 1600 px on its long side, as a JPEG, so a 6 MB camera photo goes up as a
// few hundred KB. The server makes the sizes guests see from it.
async function shrinkPhoto(file){
 try{
  const bmp=await createImageBitmap(file,{imageOrientation:'from-image'});
  const k=Math.min(1,1600/Math.max(bmp.width,bmp.height)),w=Math.round(bmp.width*k),h=Math.round(bmp.height*k);
  const c=document.createElement('canvas');c.width=w;c.height=h;
  const g=c.getContext('2d');g.fillStyle='#fff';g.fillRect(0,0,w,h);g.drawImage(bmp,0,0,w,h);bmp.close?.();
  const blob=await new Promise(r=>c.toBlob(r,'image/jpeg',.82));
  if(!blob)return file;
  if(blob.size>=file.size&&/^image\/(jpeg|png|gif)$/.test(file.type))return file;
  return new File([blob],(file.name||'photo').replace(/\.[^.]*$/,'')+'.jpg',{type:'image/jpeg'});
 }catch{return file} // a browser that can't read it: the server says if it can't either
}
// The sign-up's photos go up as soon as they are chosen.
{const f=el('photo-file');if(f){const go=el('photo-send');go.hidden=true;
 const say=t=>{let p=document.querySelector('.photo-note');if(!p){p=document.createElement('p');p.className='photo-note';p.setAttribute('role','status');f.closest('label').after(p)}p.textContent=t};
 f.onchange=async()=>{
  const all=[...f.files],slots=+f.dataset.slots||6,list=all.slice(0,slots);if(!list.length)return;
  const label=f.closest('label');label.setAttribute('aria-busy','true');f.disabled=true;
  const form=new FormData();let before=0,after=0;
  for(const [i,x] of list.entries()){say('Making photo '+(i+1)+' of '+list.length+' smaller…');const y=await shrinkPhoto(x);before+=x.size;after+=y.size;
   if(y.size>f.dataset.max*1048576){say(x.name+' is over '+f.dataset.max+' MB even after shrinking. Choose a smaller one.');label.removeAttribute('aria-busy');f.disabled=false;f.value='';return}
   form.append('photo',y,y.name)}
  const mb=n=>n>=1048576?(n/1048576).toFixed(1)+' MB':Math.max(1,Math.round(n/1024))+' KB';
  say('Uploading '+(list.length>1?list.length+' photos, ':'')+mb(after)+(after<before*.9?' (from '+mb(before)+')':'')+'…'+(all.length>slots?' Only the first '+slots+' are added.':''));
  try{const r=await fetch('/signup/photo',{method:'POST',body:form,credentials:'same-origin'});location.assign(r.url||'/signup')}
  catch{say('The upload didn’t finish. Check your connection and try again.');label.removeAttribute('aria-busy');f.disabled=false;f.value=''}
 }}}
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
 const path=node.dataset.path||node.dataset.url||("/h/"+node.dataset.slug+"/"),title=node.dataset.title||node.querySelector('h3').textContent,where=node.dataset.where||node.querySelector('.where')?.firstChild.textContent.split(' · ')[0]||'';
 const on=()=>readList('saved').some(x=>x.path===path);
 const label=()=>btn.setAttribute('aria-pressed',on());label();btn.hidden=false;
 btn.onclick=()=>{saveList('saved',on()?readList('saved').filter(x=>x.path!==path):[{title,path,where},...readList('saved')]);label()};
 node.querySelectorAll('a[data-tap=card]').forEach(a=>a.addEventListener('click',()=>look({title,path,where})));
}
document.querySelectorAll('.cards .stay,.g-card,#seen-here').forEach(hearts);
document.querySelectorAll('.cards .stay').forEach(node=>{
 // WhatsApp, with the hotel's place on the map too (T110); without this script, the link alone
 const {lat,lng,link}=node.dataset;
 node.querySelector('.share').href='https://wa.me/?text='+encodeURIComponent('*'+node.querySelector('h3').textContent.replaceAll('*','')+'*\n'+node.querySelector('.where').textContent.split(' · ')[0].trim()+'\nMap: https://www.google.com/maps/search/?api=1&query='+lat+','+lng+'\nMore: '+link);
});

// The row of days opens on the guest's own day.
{const row=document.querySelector('.days'),here=row?.querySelector('[aria-current]');if(here)row.scrollLeft=here.offsetLeft-row.offsetLeft-(row.clientWidth-here.offsetWidth)/2}
// Keep both date fields and both price bounds consistent on-screen.
for(const form of document.querySelectorAll('form[action="/find"]')){
 const pair=(low,high,message)=>{
  const a=form.elements.namedItem(low),b=form.elements.namedItem(high);
  if(!a||!b)return;
  const check=()=>b.setCustomValidity(a.value&&b.value&&(low==='min'?+a.value>+b.value:a.value>=b.value)?message:'');
  a.addEventListener('input',check);b.addEventListener('input',check);check();
 };
 pair('check_in','check_out','Check out must be after check in.');
 pair('min','max','Maximum must be at least the minimum.');
}
// ---- suggestions while typing: places, then hotels. Enter still searches.
document.querySelectorAll('input[data-suggest]').forEach((box,n)=>{
 const form=box.form,list=document.createElement('ul');let timer,asked=0,at=-1,pending;
 list.className='sug';list.id='sug-'+n;list.setAttribute('role','listbox');list.setAttribute('aria-label','Suggestions');
 for(const [k,v] of [['role','combobox'],['aria-autocomplete','list'],['aria-expanded','false'],['aria-controls',list.id]])box.setAttribute(k,v);
 const shut=()=>{asked++;pending?.abort();clearTimeout(timer);list.remove();at=-1;box.setAttribute('aria-expanded','false');box.removeAttribute('aria-activedescendant')};
 const mark=i=>{const all=[...list.querySelectorAll('a')];at=(i+all.length+1)%(all.length+1);if(at===all.length)at=-1;all.forEach((a,j)=>a.setAttribute('aria-selected',j===at));
  if(at<0)box.removeAttribute('aria-activedescendant');else{box.setAttribute('aria-activedescendant',all[at].id);all[at].scrollIntoView({block:'nearest'})}};
 // T165: the list floats right under the box, above the dates and anything
 // else, and is never taller than the screen left above the phone's keyboard.
 const place=()=>{
  if(!list.isConnected)return;
  list.style.top=(box.getBoundingClientRect().bottom-form.getBoundingClientRect().top+6)+'px';
  const vv=window.visualViewport,low=(vv?vv.offsetTop+vv.height:innerHeight),room=low-box.getBoundingClientRect().bottom-12;
  list.style.maxHeight=Math.max(150,Math.min(room,440))+'px';
 };
 // On a phone, bring the box near the top when it is used, so there is room
 // under it for the suggestions.
 box.addEventListener('focus',()=>{
  if(innerWidth>760)return;
  const head=document.querySelector('header')?.getBoundingClientRect().bottom||0,top=box.getBoundingClientRect().top;
  if(top>head+16)setTimeout(()=>window.scrollBy({top:top-head-12,behavior:'smooth'}),120);
 });
 addEventListener('resize',place);window.visualViewport?.addEventListener('resize',place);addEventListener('scroll',place,{passive:true});
 box.addEventListener('input',()=>{
  shut();const q=box.value.trim();if(q.length<2)return;
  timer=setTimeout(async()=>{
   const me=++asked;
   try{
    pending=new AbortController();
    const res=await fetch('/api/suggest?q='+encodeURIComponent(q.toLowerCase()),{signal:pending.signal});if(!res.ok||me!==asked)return;
    const found=await res.json();if(me!==asked)return;if(!found.length)return shut();
    const choices=new FormData(form);
    const filters=['min','max','rating','sort','pay','verified','open','free','cancel','has'];
    const keep=choices.get('check_in')||+choices.get('adults')>1||+choices.get('children')||+choices.get('rooms')>1||
     filters.some(k=>choices.get(k)&&choices.get(k)!=='distance');
    list.replaceChildren(...found.map((s,i)=>{
     const li=document.createElement('li'),a=document.createElement('a'),b=document.createElement('b'),w=document.createElement('span');
     li.setAttribute('role','none');a.setAttribute('role','option');a.setAttribute('aria-selected','false');a.id=list.id+'-'+i;a.tabIndex=-1;a.href=s.url;
     if(s.kind==='book'||(keep&&(s.kind==='town'||s.kind==='state'))){
      const dest=new URL(s.kind==='book'?a.href:'/find',location.origin);
      for(const key of ['check_in','check_out','adults','children','rooms']){
       if(choices.get(key))dest.searchParams.set(key,choices.get(key));
      }
      if(s.kind!=='book'){
       // A town name can occur in several states. Keep the selected place.
       const [,root,state]=new URL(a.href).pathname.split('/');
       if(state&&(root==='directory'||root==='hotels')){
        dest.searchParams.set('state',decodeURIComponent(state));
        if(s.kind==='town')dest.searchParams.set('city',s.name);
       }else dest.searchParams.set('q',s.name);
       for(const key of filters){
        for(const v of choices.getAll(key))if(v&&v!=='distance')dest.searchParams.append(key,v);
       }
      }
      a.href=dest.href;
     }
     b.textContent=s.name;w.textContent=(s.where||'')+(s.kind==='book'?' · View rooms':'');a.append(b,w);li.append(a);return li}));
    at=-1;form.append(list);place();box.setAttribute('aria-expanded','true');
   }catch{}
  },160);
 });
 box.addEventListener('keydown',e=>{
  if(e.key==='Escape'&&list.isConnected){e.preventDefault();shut()}
  else if((e.key==='ArrowDown'||e.key==='ArrowUp')&&list.isConnected){e.preventDefault();mark(e.key==='ArrowDown'?at+1:at<0?list.childElementCount-1:at-1)}
  else if(e.key==='Enter'&&at>=0){e.preventDefault();list.querySelectorAll('a')[at].click()}
 });
 form.addEventListener('submit',shut);
 document.addEventListener('click',e=>{if(e.target!==box&&!list.contains(e.target))shut()});
 box.addEventListener('blur',()=>setTimeout(()=>{if(!list.contains(document.activeElement)&&document.activeElement!==box)shut()},200));
});

// T182: the home search shows one line, the place, Near me and Search. Dates
// and guests open with the small button under it, or when the place is
// tapped; they stay open when they already hold something (back button).
document.querySelectorAll('form.trip').forEach(f=>{
 const more=f.querySelector('.trip-more'),d=f.querySelector('.trip-dates');if(!more||!d)return;
 const set=open=>{f.classList.toggle('compact',!open);more.setAttribute('aria-expanded',open);more.textContent=open?'Hide dates and guests':'Add dates and guests'};
 const held=()=>{if(f.classList.contains('trip-ready'))return;if([...d.querySelectorAll('input')].some(i=>i.value!==i.defaultValue))set(true)};
 set(false);held();addEventListener('pageshow',held);addEventListener('load',held); // the browser puts back what was typed after this runs
 more.onclick=()=>{const open=f.classList.contains('compact');set(open);if(open)d.querySelector('input')?.focus()};
 f.querySelector('input[name=q]')?.addEventListener('pointerdown',()=>!f.classList.contains('trip-ready')&&f.classList.contains('compact')&&set(true));
});

// T187: after a search on a phone, dates and guests fold away under one line
// that says what they are. Without this script they all show, as before.
{const f=document.querySelector('form.sbar'),q=f?.elements.namedItem('q');
 if(f&&(q.value||new URLSearchParams(location.search).get('state'))){
  const v=n=>f.elements.namedItem(n)?.value||'',b=document.createElement('button');b.type='button';b.className='sbar-more';
  const day=x=>new Date(x+'T12:00').toLocaleDateString('en-GB',{day:'numeric',month:'short'}),some=(n,one,many)=>n+' '+(n==1?one:many);
  const words=()=>{const kids=+v('children'),rooms=+v('rooms');
   return (v('check_in')&&v('check_out')?day(v('check_in'))+' to '+day(v('check_out'))+' · ':'')+some(v('adults')||1,'adult','adults')+(kids?', '+some(kids,'child','children'):'')+(rooms>1?', '+rooms+' rooms':'')};
  const set=open=>{f.classList.toggle('slim',!open);b.setAttribute('aria-expanded',open);b.textContent=open?'Hide dates and guests':(v('check_in')&&v('check_out')?'':'Add dates · ')+words()+' ▾'};
  b.onclick=()=>{const open=f.classList.contains('slim');set(open);if(open)f.elements.namedItem('check_in').focus()};
  f.append(b);set(false);
  f.addEventListener('invalid',()=>{if(!f.classList.contains('trip-ready'))set(true)},true); // never hide a field the browser wants put right
  addEventListener('pageshow',()=>f.classList.contains('slim')&&set(false));
 }}
