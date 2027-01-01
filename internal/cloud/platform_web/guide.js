// The hotel guide's pages: the map and the photos (near.js has "near me"). Everything else on
// them works without this file.
(()=>{
const hint=el('hint');
const make=(tag,text,cls)=>{const n=document.createElement(tag);if(text)n.textContent=text;if(cls)n.className=cls;return n};
const link=(text,href,cls)=>{const a=make('a',text,cls);a.href=href;return a};
// The map asks only for what is in view; the server groups crowded places.
const sum=h=>{const d=make('div');d.append(link(h.name,h.url),make('br'),h.address||'');if(h.roughly)d.append(make('p','The pin shows its street, not the exact building.','g-rough'));if(h.phone)d.append(make('br'),link('Call','tel:'+h.phone));d.append(make('br'),'No online booking yet');return d};
// A number on the map: the towns behind it, each with its list.
const nameOf=x=>x.name||(x.state==='FCT'?'Abuja (FCT)':x.state+' State'),hotels=n=>n===1?'1 hotel':n.toLocaleString('en')+' hotels';
const title=a=>hotels(a.n)+(a.areas.length===1?' in '+nameOf(a.areas[0]):' in this area');
const behind=a=>{const d=make('div',null,'g-behind');d.append(make('b',title(a)));if(!a.whole)d.append(make('p','Their exact places are not checked yet.'));const u=make('ul');for(const x of a.areas){const i=make('li');i.append(link(a.areas.length>1?nameOf(x)+' ('+x.n+')':'See the list','/directory/'+encodeURIComponent(x.state)+(x.name?'/'+encodeURIComponent(x.name):'')));u.append(i)}d.append(u);if(a.more)d.append(make('p','and '+a.more+' more places. Zoom in to see them.'));return d};

// ---- what a view shows, asked for in whole steps (T232)
// A view is made a little bigger, out to lines that are the same for everyone.
// So a small move needs no question at all, the browser and the server can
// both use an answer again, and an address says less about where one looks.
const kept=new Map();let going;
const least=(z,c,box)=>[0,1].map(i=>{const h=(i?box.clientHeight:box.clientWidth)/2/256/2**z;return [c[i]-h,c[i]+h]});
const steps=(z,c,box)=>least(z,c,box).map(([a,b])=>[Math.floor(a*2**z-.2),Math.ceil(b*2**z+.2)]);
const inside=(big,z,c,box)=>least(z,c,box).every(([a,b],i)=>a*2**z>=big[i][0]&&b*2**z<=big[i][1]);
const latOf=y=>Math.atan(Math.sinh(Math.PI*(1-2*y)))*180/Math.PI;
function view(z,at,state){
 const n=2**z,f=(x,most)=>Math.max(-most,Math.min(most,x)).toFixed(5),[[w,e],[t,b]]=at;
 const q=new URLSearchParams({w:f(w/n*360-180,180),s:f(latOf(b/n),85),e:f(e/n*360-180,180),n:f(latOf(t/n),85),z,...state&&{state}}).toString();
 const have=kept.get(q);
 if(have&&Date.now()-have.at<3e5)return have.answer;
 going?.abort();const stop=going=new AbortController();
 const answer=fetch('/api/directory/view?'+q,{signal:stop.signal}).then(r=>{if(!r.ok)throw new Error(r.status);return r.json()}).finally(()=>{if(going===stop)going=null});
 answer.catch(()=>{if(kept.get(q)?.answer===answer)kept.delete(q)});
 kept.delete(q);kept.set(q,{answer,at:Date.now()});if(kept.size>40)kept.delete(kept.keys().next().value);
 return answer;
}
const first=()=>{const d=el('map').dataset,near=+(el('g-maps')?.dataset.start||11);return d.lat?[+d.lat,+d.lng,el('g-one')?16:near]:[8.7,8.1,near]};
// The map's squares and hotels, asked for while its own code is on the way.
function ahead(){
 if(window.L)return;
 const [lat,lng,z]=first(),box=el('map'),c=flat(lat,lng);
 squaresAt(box,z,c);if(!el('g-one'))view(z,steps(z,c,box),el('g-maps').dataset.state).catch(()=>{});
}
let goTo;
async function guideMap(){
 ahead();await loadMap();
 const box=el('g-maps'),node=el('map'),[lat,lng,near]=first();
 map.invalidateSize();map.setView([lat,lng],near,{animate:false});
 L.control.scale({imperial:false}).addTo(map);
 if(el('g-one')){L.marker(map.getCenter(),{icon:pinIcon,title:el('g-one').dataset.name,alt:el('g-one').dataset.name}).addTo(map);return}
 const layer=L.layerGroup().addTo(map),round=L.icon({...pinIcon.options,className:'g-street'}),drawn=new Map();let asked=0,has;
 const area=(a,z)=>{const m=L.marker([a.lat,a.lng],{title:title(a),alt:title(a),zIndexOffset:-500,icon:L.divIcon({className:'g-area',html:'<b>'+(+a.n).toLocaleString('en')+'</b>',iconSize:[48,48]})});
  return a.whole||a.areas.length>1&&z<13?m.on('click',()=>map.setView([a.lat,a.lng],a.whole?9:Math.min(18,z+2))):m.bindPopup(()=>behind(a))};
 const pin=p=>p.n>1?L.marker([p.lat,p.lng],{title:p.n+' hotels',alt:p.n+' hotels',icon:L.divIcon({className:'g-group',html:'<b>'+(+p.n)+'</b>',iconSize:[40,40]})}).on('click',()=>map.setView([p.lat,p.lng],Math.min(18,map.getZoom()+2)))
  :L.marker([p.lat,p.lng],{icon:p.roughly?round:pinIcon,title:p.name,alt:p.name+(p.roughly?', street only':'')}).bindPopup(()=>sum(p));
 const load=async()=>{
  const z=map.getZoom(),o=map.getCenter(),c=flat(o.lat,o.lng);
  if(has&&has.z===z&&inside(has.at,z,c,node)){asked++;going?.abort();return} // all of it is drawn already
  const n=++asked,at=steps(z,c,node);
  let got;try{got=await view(z,at,box.dataset.state)}catch(e){if(n===asked){hint.textContent='The hotels on the map couldn’t load. Move the map to try again.';hint.dataset.map=1}return}
  if(n!==asked)return;
  has={z,at};if(hint.dataset.map){hint.textContent='';delete hint.dataset.map}
  // Marks that stay are left alone, so nothing blinks and an open one stays open.
  const want=new Map([...got.marks.map(a=>['a'+z+JSON.stringify(a),()=>area(a,z)]),...got.pins.map(p=>['p'+JSON.stringify(p),()=>pin(p)])]);
  for(const [k,m] of drawn)if(!want.has(k)){layer.removeLayer(m);drawn.delete(k)}
  for(const [k,m] of want)if(!drawn.has(k))drawn.set(k,m().addTo(layer));
  const left=got.unplaced;el('g-left').textContent=left?left.toLocaleString('en')+(left===1?' more hotel is':' more hotels are')+' in this state, but our map doesn’t have '+(left===1?'its':'their')+' town. '+(left===1?'It is':'They are')+' in the list below.':'';
 };
 map.on('moveend',load);
 // While the map still glides to its new zoom, that view is already asked for.
 map.on('zoomanim',e=>{if(e.zoom===Math.round(e.zoom)){const c=flat(e.center.lat,e.center.lng);view(e.zoom,steps(e.zoom,c,node),box.dataset.state).catch(()=>{})}});
 let flag;goTo=(p,z)=>{flag?.remove();flag=L.circleMarker([p.lat,p.lng],{radius:9,color:'#fff',weight:3,fillColor:'#b45309',fillOpacity:1}).bindTooltip(p.name,{permanent:true,direction:'top',offset:[0,-8]}).addTo(map);map.setView([p.lat,p.lng],z)};
 await load();
}

// ---- the hotels closest to a place people know: an airport, a market
const far=m=>m<950?Math.max(10,Math.round(m/10)*10)+' m':(m/1000).toFixed(m<99500?1:0)+' km';
const seek=el('g-find');
if(seek){
 const box=el('g-place'),list=el('g-places'),out=el('g-closest');let clock,ask,n=0;
 const json=u=>{ask?.abort();ask=new AbortController();return fetch(u,{signal:ask.signal}).then(r=>{if(!r.ok)throw new Error(r.status);return r.json()})};
 const wrong=e=>{if(e.name!=='AbortError')out.replaceChildren(make('p','That didn’t load. Please try again.'))};
 const choose=async p=>{
  const i=++n;clearTimeout(clock);list.replaceChildren();box.value=p.name;out.replaceChildren(make('p','Looking for the closest hotels…'));goTo?.(p,14);
  const got=await json('/api/directory/places/'+p.id);if(i!==n)return;
  got.hotels.splice(5);
  const u=make('ol');
  for(const h of got.hotels){const l=make('li'),a=link(h.name,h.url);l.append(a,make('span',(h.roughly?'about ':'')+far(h.m)));u.append(l)}
  const say=[],near=got.around;
  if(got.hotels.length)say.push(make('h3','Closest to '+p.name),u,make('p','In a straight line. The road is longer. Only hotels whose place we have checked are here.','muted small'));
  else say.push(make('h3',near?'Hotels in '+near.name:'We don’t know a hotel close to '+p.name));
  if(near){ // by their address: nobody has checked where they are, so no distance
   if(got.hotels.length)say.push(make('h3','More in '+near.name));
   const w=make('ol');for(const h of near.hotels.slice(0,5)){const l=make('li'),d=make('div');d.append(link(h.name,h.url),make('small',h.where));l.append(d);w.append(l)}
   say.push(make('p',(near.total===1?'This hotel gives':'These '+hotels(near.total)+' give')+' an address there. We haven’t checked the exact place'+(near.total===1?'':'s')+' yet, so we can’t say how far from '+p.name+'.','muted small'),w,link('See every hotel in '+near.name,near.url,'btn light'));
  }
  out.replaceChildren(...say);
  const spots=got.hotels.filter(h=>h.lat);
  if(goTo&&spots.length)map.fitBounds([[p.lat,p.lng],...spots.map(h=>[h.lat,h.lng])],{padding:[48,48],maxZoom:16});
 };
 const look=async first=>{
  const q=box.value.trim(),i=++n;if(q.length<2){ask?.abort();list.replaceChildren();return}
  const got=await json('/api/directory/places?'+new URLSearchParams({q,state:el('g-maps').dataset.state}));if(i!==n)return;
  if(first&&got.length===1)return choose(got[0]);
  list.replaceChildren(...got.length?got.map(p=>{const l=make('li'),b=make('button');b.type='button';b.append(make('b',p.name),make('small',p.kind+(p.where?' '+p.where:'')));b.onclick=()=>choose(p).catch(wrong);l.append(b);return l}):[make('li','We don’t know that place. Try another name for it.')]);
 };
 box.oninput=()=>{clearTimeout(clock);clock=setTimeout(()=>look().catch(wrong),180)};
 seek.onsubmit=e=>{e.preventDefault();clearTimeout(clock);look(true).catch(wrong)};
}
const toggle=el('g-map');
if(toggle)toggle.onpointerdown=toggle.onpointerenter=()=>loadMap().catch(()=>{}); // a finger or mouse on the button: a small head start
if(toggle)toggle.onclick=()=>{
 const maps=el('g-maps'),open=maps.hidden;maps.hidden=!open;
 toggle.textContent=open?'Hide map':'Show map';toggle.setAttribute('aria-expanded',open);
 if(open&&!maps.dataset.done){maps.dataset.done=1;guideMap().catch(()=>{maps.hidden=true;delete maps.dataset.done;hint.textContent='The map couldn’t load. Please try again.';toggle.textContent='Show map'})}
};
// "Map" in the bar at the foot of a phone leads here with the map open (T238).
const tab=el('map-tab');
const openMap=()=>{if(!toggle||location.hash!=='#hotel-map')return;if(el('g-maps').hidden)toggle.click();
 document.querySelectorAll('.tabs [aria-current]').forEach(a=>a.removeAttribute('aria-current'));tab?.setAttribute('aria-current','page');
 el('g-maps').scrollIntoView({block:'start'})};
addEventListener('hashchange',openMap);openMap();
tab?.addEventListener('click',e=>{if(toggle&&location.pathname==='/directory'&&location.hash==='#hotel-map'){e.preventDefault();openMap()}});
const one=()=>{if(!askMap(el('g-one'),one))new IntersectionObserver((x,o)=>{if(x.some(i=>i.isIntersecting)){o.disconnect();guideMap().catch(()=>el('g-one').hidden=true)}},{rootMargin:'200px'}).observe(el('g-one'))};
if(el('g-one'))one();

// Photos over the whole screen. The page works without this (each photo has an
// address); here they become one row to swipe, with the browser's own scrolling
// and pinching. Only the photo in view and its neighbours are asked for.
const views=el('g-views');
if(views&&window.HTMLDialogElement){
 const all=[...views.children].map((v,i)=>({src:v.querySelector('img').src,alt:v.querySelector('img').alt,cap:v.querySelector('strong').textContent,group:v.dataset.group,i}));
 const box=make('dialog',null,'g-full'),bar=make('div',null,'g-bar'),count=make('span'),kinds=make('div',null,'g-sets'),shut=make('button','×','g-x'),row=make('div',null,'g-row'),back=make('button','‹','g-turn back'),next=make('button','›','g-turn next'),cap=make('p',null,'g-cap');
 let now=0,list=all,from=null,pushed=false;
 box.setAttribute('aria-label','Photos of '+views.dataset.name);count.setAttribute('role','status');row.tabIndex=0;row.setAttribute('role','group');row.setAttribute('aria-label','Photos. Swipe, or use the arrow keys');
 for(const [b,t] of [[shut,'Close the photos'],[back,'Previous photo'],[next,'Next photo']]){b.type='button';b.setAttribute('aria-label',t)}
 bar.append(count,kinds,shut);box.append(bar,row,back,next,cap);document.body.append(box);views.remove();
 const calm=matchMedia('(prefers-reduced-motion:reduce)').matches;
 const near=()=>{[...row.children].forEach((s,i)=>{const pic=s.firstChild;if(Math.abs(i-now)<2&&!pic.src)pic.src=list[i].src;if(i!==now)s.classList.remove('big')});count.textContent=(now+1)+' of '+list.length;cap.textContent=list[now].cap;back.disabled=!now;next.disabled=now===list.length-1};
 const go=(i,fast)=>{now=Math.max(0,Math.min(list.length-1,i));near();row.scrollTo({left:now*row.clientWidth,behavior:fast||calm?'instant':'smooth'})};
 const fill=i=>{row.replaceChildren(...list.map(p=>{const s=make('div',null,'g-slide'),m=make('img');m.alt=p.alt;m.decoding='async';m.onload=()=>s.classList.add('here');m.onerror=()=>{s.classList.add('here');s.replaceChildren(m,make('p','This photo couldn’t load.'))};m.ondblclick=()=>s.classList.toggle('big');s.append(m);return s}));go(i,true)};
 const sets=(views.dataset.groups||'').split(',').filter(Boolean);
 if(sets.length)for(const g of ['All',...sets]){const b=make('button',g);b.type='button';b.setAttribute('aria-pressed',g==='All');b.onclick=()=>{for(const x of kinds.children)x.setAttribute('aria-pressed',x===b);list=g==='All'?all:all.filter(p=>p.group===g);fill(0)};kinds.append(b)}
 const open=i=>{from=document.activeElement;list=all;[...kinds.children].forEach((b,n)=>b.setAttribute('aria-pressed',!n));box.showModal();document.documentElement.classList.add('g-still');fill(i);if(!pushed){history.pushState({photos:1},'');pushed=true}};
 const closed=()=>{document.documentElement.classList.remove('g-still');from?.focus?.({preventScroll:true})};
 box.addEventListener('close',()=>{closed();if(pushed){pushed=false;history.back()}});
 addEventListener('popstate',()=>{if(box.open){pushed=false;box.close()}});
 shut.onclick=()=>box.close();back.onclick=()=>go(now-1);next.onclick=()=>go(now+1);
 box.addEventListener('keydown',e=>{const d={ArrowRight:1,ArrowLeft:-1}[e.key];if(d&&!row.querySelector('.big')){e.preventDefault();go(now+d)}});
 let wait=0;row.addEventListener('scroll',()=>{clearTimeout(wait);wait=setTimeout(()=>{const i=Math.round(row.scrollLeft/row.clientWidth);if(i!==now&&list[i]){now=i;near()}},60)},{passive:true});
 addEventListener('resize',()=>{if(box.open)go(now,true)});
 document.querySelectorAll('.g-pics a').forEach(a=>a.addEventListener('click',e=>{e.preventDefault();open(+a.hash.slice(7)||0)}));
 const asked=/^#photo-(\d+)$/.exec(location.hash);
 if(asked&&all[+asked[1]]){history.replaceState(null,'',location.pathname+location.search);open(+asked[1])}
}
})();
// Back on a hotel's page (T248): to where the guest came from, at the same
// place in the list. Photos and "Choose dates" add steps inside the page, so
// keep going back until the page is left. Opened from outside: the link's list.
(()=>{const b=document.querySelector('.g-back');let going=false;
 if(!b||!document.referrer.startsWith(location.origin+'/')||history.length<2)return;
 addEventListener('popstate',()=>{if(going)history.back()});addEventListener('pageshow',()=>{going=false});
 b.addEventListener('click',e=>{if(e.metaKey||e.ctrlKey||e.shiftKey)return;e.preventDefault();going=true;history.back()})})();
