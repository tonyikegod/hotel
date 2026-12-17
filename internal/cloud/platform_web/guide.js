// The hotel guide's pages: hotels near me, and the map. Everything else on
// them works without this file.
(()=>{
const box=el('g-near-list'),hint=el('hint'),btn=el('g-near');
const make=(tag,text,cls)=>{const n=document.createElement(tag);if(text)n.textContent=text;if(cls)n.className=cls;return n};
const link=(text,href,cls)=>{const a=make('a',text,cls);a.href=href;return a};
if(btn)btn.onclick=async()=>{
 if(btn.getAttribute('aria-busy'))return;
 if(!navigator.geolocation){hint.textContent='This browser can’t share a location. Choose a state instead.';return}
 btn.setAttribute('aria-busy','true');hint.textContent='Finding you…';
 try{
  const {coords:c}=await position(true);
  const res=await fetch('/api/directory/near',{method:'POST',body:new URLSearchParams({lat:c.latitude,lng:c.longitude})});
  if(!res.ok)throw 0;
  const {hotels}=await res.json(),list=make('ul',null,'guide');
  for(const h of hotels){
   const li=make('li',null,'g-card'),mid=make('div'),head=make('h2');
   head.append(link(h.name,h.url));
   mid.append(head,make('p',[h.address,h.city,h.state].filter((x,i,all)=>x&&!(i&&all.slice(0,i).join(' ').toLowerCase().includes(x.toLowerCase()))).join(', ')),make('p',h.km+' km away in a straight line · Directory only','tag'));
   li.append(mid);
   if(h.phone){const a=link('Call','tel:'+h.phone,'btn light call');a.setAttribute('aria-label','Call '+h.name);li.append(a)}
   list.append(li);
  }
  box.replaceChildren(...(hotels.length?[make('h2','Closest to you'),list]:[]));
  hint.textContent=hotels.length?'':'We have no checked hotel positions yet. Choose a state instead.';
 }catch(e){hint.textContent=e?.code===1?'Your location is blocked for this site. Choose a state instead.':'We couldn’t find hotels near you. Try again, or choose a state.'}
 btn.removeAttribute('aria-busy');
};

// The map asks only for what is in view; the server groups crowded places.
const sum=h=>{const d=make('div');d.append(link(h.name,h.url),make('br'),h.address||'');if(h.phone)d.append(make('br'),link('Call','tel:'+h.phone));d.append(make('br'),'Online booking not available');return d};
async function guideMap(){
 await loadMap();
 const node=el('map'),layer=L.layerGroup().addTo(map);let asked=0;
 if(node.dataset.lat)map.setView([+node.dataset.lat,+node.dataset.lng],el('g-one')?16:11);
 map.invalidateSize();
 if(el('g-one')){L.marker(map.getCenter(),{icon:pinIcon,title:el('g-one').dataset.name,alt:el('g-one').dataset.name}).addTo(map);return}
 const load=async()=>{
  const b=map.getBounds().pad(.1),n=++asked,f=x=>x.toFixed(2);
  const res=await fetch('/api/directory/pins?'+new URLSearchParams({w:f(b.getWest()),s:f(b.getSouth()),e:f(b.getEast()),n:f(b.getNorth()),z:map.getZoom()}));
  if(!res.ok||n!==asked)return;
  const pins=await res.json();layer.clearLayers();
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
})();
