// The hotel guide's pages: the map and the photos (near.js has "near me"). Everything else on
// them works without this file.
(()=>{
const hint=el('hint');
const make=(tag,text,cls)=>{const n=document.createElement(tag);if(text)n.textContent=text;if(cls)n.className=cls;return n};
const link=(text,href,cls)=>{const a=make('a',text,cls);a.href=href;return a};
// The map asks only for what is in view; the server groups crowded places.
const sum=h=>{const d=make('div');d.append(link(h.name,h.url),make('br'),h.address||'');if(h.phone)d.append(make('br'),link('Call','tel:'+h.phone));d.append(make('br'),'Online booking not available');return d};
// A number on the map: the towns behind it, each with its list.
const nameOf=x=>x.name||(x.state==='FCT'?'Abuja (FCT)':x.state+' State'),hotels=n=>n===1?'1 hotel':n.toLocaleString('en')+' hotels';
const title=a=>hotels(a.n)+(a.areas.length===1?' in '+nameOf(a.areas[0]):' in this area');
const behind=a=>{const d=make('div',null,'g-behind');d.append(make('b',title(a)));if(!a.whole)d.append(make('p','Their exact places are not checked yet.'));const u=make('ul');for(const x of a.areas){const i=make('li');i.append(link(a.areas.length>1?nameOf(x)+' ('+x.n+')':'See the list','/directory/'+encodeURIComponent(x.state)+(x.name?'/'+encodeURIComponent(x.name):'')));u.append(i)}d.append(u);if(a.more)d.append(make('p','and '+a.more+' more places. Zoom in to see them.'));return d};
async function guideMap(){
 await loadMap();
 const node=el('map'),layer=L.layerGroup().addTo(map);let asked=0;
 const box=el('g-maps'),near=+(box?.dataset.start||11);
 if(node.dataset.lat)map.setView([+node.dataset.lat,+node.dataset.lng],el('g-one')?16:near);else map.setView([8.7,8.1],near);
 map.invalidateSize();
 if(el('g-one')){L.marker(map.getCenter(),{icon:pinIcon,title:el('g-one').dataset.name,alt:el('g-one').dataset.name}).addTo(map);return}
 const load=async()=>{
  const b=map.getBounds().pad(.1),n=++asked,f=x=>x.toFixed(2),z=map.getZoom(),state=box.dataset.state;
  const ask={w:f(b.getWest()),s:f(b.getSouth()),e:f(b.getEast()),n:f(b.getNorth()),z},get=(what,q)=>fetch('/api/directory/'+what+'?'+new URLSearchParams(q)).then(r=>{if(!r.ok)throw new Error(r.status);return r.json()});
  // Far out every hotel is in its state's number, so no pins then (StatesTo in areas.go).
  const [pins,areas]=await Promise.all([z>7?get('pins',ask):[],get('areas',state?{...ask,state}:ask)]);
  if(n!==asked)return;
  layer.clearLayers();
  for(const a of areas.marks){const m=L.marker([a.lat,a.lng],{title:title(a),alt:title(a),zIndexOffset:-500,icon:L.divIcon({className:'g-area',html:'<b>'+(+a.n).toLocaleString('en')+'</b>',iconSize:[48,48]})}).addTo(layer);
   if(a.whole||a.areas.length>1&&z<13)m.on('click',()=>map.setView([a.lat,a.lng],a.whole?9:Math.min(18,z+2)));else m.bindPopup(()=>behind(a))}
  const left=areas.unplaced;el('g-left').textContent=left?left.toLocaleString('en')+(left===1?' more hotel is':' more hotels are')+' in this state, but our map doesn’t have '+(left===1?'its':'their')+' town. '+(left===1?'It is':'They are')+' in the list below.':'';
  for(const p of pins){
   if(p.n>1)L.marker([p.lat,p.lng],{title:p.n+' hotels',icon:L.divIcon({className:'g-group',html:'<b>'+(+p.n)+'</b>',iconSize:[40,40]})}).on('click',()=>map.setView([p.lat,p.lng],Math.min(18,map.getZoom()+2))).addTo(layer);
   else L.marker([p.lat,p.lng],{icon:pinIcon,title:p.name,alt:p.name}).bindPopup(()=>sum(p)).addTo(layer);
  }
 };
 map.on('moveend',()=>load().catch(()=>{}));await load();
}
const toggle=el('g-map');
if(toggle)toggle.onclick=()=>{
 const maps=el('g-maps'),open=maps.hidden;maps.hidden=!open;
 toggle.textContent=open?'Hide map':'Show map';toggle.setAttribute('aria-expanded',open);
 if(open&&!maps.dataset.done){maps.dataset.done=1;guideMap().catch(()=>{maps.hidden=true;delete maps.dataset.done;hint.textContent='The map couldn’t load. Please try again.';toggle.textContent='Show map'})}
};
if(el('g-one'))new IntersectionObserver((x,o)=>{if(x.some(i=>i.isIntersecting)){o.disconnect();guideMap().catch(()=>el('g-one').hidden=true)}},{rootMargin:'200px'}).observe(el('g-one'));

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
