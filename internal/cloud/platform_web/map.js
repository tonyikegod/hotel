// Loaded by app.js once someone is about to see a map, and by the sign-up's
// map pin step.
const mapNode=el('map'),map=L.map(mapNode,{attributionControl:false,scrollWheelZoom:false}).setView([9,8],5);
L.control.attribution({prefix:false}).addTo(map);
const credit=document.createElement('span');
credit.textContent=mapNode.dataset.credit;
const osm='<a href="https://www.openstreetmap.org/copyright">© OpenStreetMap contributors</a> ';
// Our own map of Nigeria (T75), drawn here from small squares this site
// serves. The outside picture map takes over when ours can't be shown: no
// map file, no drawing library, squares that fail, or a place off its edge.
let ours,edge,under,shown;
function outside(){
 if(under)map.removeLayer(under);
 ours=edge=null;map.setMaxBounds(null);map.setMinZoom(0);
 under=L.tileLayer(mapNode.dataset.tiles,{maxZoom:19,attribution:osm+credit.innerHTML});
 if(shown)under.addTo(map);
}
// Nothing is fetched until the first view is set, so no square is wasted.
const show=()=>{if(!shown){shown=true;under.addTo(map)}};
// Call before showing points: our map ends at Nigeria's borders.
const reach=points=>{if(edge&&!points.every(p=>edge.contains(p)))outside()};
if(mapNode.dataset.own&&window.protomapsL){
 const [west,south,east,north]=mapNode.dataset.bounds.split(',').map(Number);
 let failed=0;
 const squares={getZxy:async(z,x,y,signal)=>{
  try{
   const res=await fetch(mapNode.dataset.own+z+'/'+x+'/'+y,{signal});
   if(!res.ok)throw new Error('map '+res.status);
   const data=res.status===204?null:await res.arrayBuffer();
   failed=0;return data&&{data};
  }catch(e){
   if(e.name!=='AbortError'&&++failed===3&&ours)outside();
   if(e.name!=='AbortError')return null;
   throw e;
  }
 }};
 edge=L.latLngBounds([south,west],[north,east]);
 under=ours=protomapsL.leafletLayer({url:squares,maxDataZoom:+mapNode.dataset.zoom,flavor:'light',lang:'en',maxZoom:19,
  devicePixelRatio:Math.min(2,window.devicePixelRatio||1),
  attribution:osm+'<a href="https://protomaps.com">Protomaps</a>'});
 ours.backgroundColor='#e2dfda'; // past the edge looks like land, not a hole
 map.setMinZoom(5).setMaxBounds(edge.pad(.3));
}else outside();
// Drawn here rather than downloaded, so a hotel's pin shows with the map.
const pinIcon=L.icon({iconSize:[28,38],iconAnchor:[14,37],popupAnchor:[0,-34],tooltipAnchor:[0,-34],iconUrl:'data:image/svg+xml,'+encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 28 38"><path d="M14 1a13 13 0 0 0-13 13c0 9 13 23 13 23s13-14 13-23a13 13 0 0 0-13-13z" fill="#1d4ed8" stroke="#fff" stroke-width="2"/><circle cx="14" cy="14" r="5" fill="#fff"/></svg>')});
if(!el('nearest'))setTimeout(show); // the home page waits for drawNear
const blue=getComputedStyle(document.body).getPropertyValue('--blue').trim();
const tag=text=>{const b=document.createElement('strong');b.textContent=text;return b};
window.sizeMap=()=>map.invalidateSize();
if(el('gps')){
 let pin,ring,byHand=false,hunt=0;
 const metres=m=>m<950?Math.round(m)+' m':(m/1000).toFixed(1)+' km';
 function move(point,auto){
  reach([point]);
  if(!pin)pin=L.marker(point,{icon:pinIcon,draggable:true,title:'Your hotel'}).addTo(map).on('dragend',()=>move(pin.getLatLng()));
  pin.setLatLng(point);
  el('lat').value=point.lat.toFixed(6);el('lng').value=point.lng.toFixed(6);
  document.querySelector('[name=link]').value='';
  if(!auto){byHand=true;hunt++;ring?.remove();ring=null;el('accuracy').textContent='✓ Pin placed. Drag it if it isn’t on your hotel.'}
 }
 if(el('lat').value&&el('lng').value){const point=L.latLng(+el('lat').value,+el('lng').value);move(point);map.setView(point,16)}
 map.on('click',e=>move(e.latlng));
 const gps=el('gps'),say=t=>el('accuracy').textContent=t;
 // Where the phone is, as exact as its satellites can make it (T116): the
 // first answer quickly, then up to five more, each moving the pin closer,
 // until it is right to about 8 m. A pin they placed by hand is never moved.
 const shown=c=>{
  const point=L.latLng(c.latitude,c.longitude),off=c.accuracy;
  ring?.remove();ring=L.circle(point,{radius:off,color:'#1d4ed8',weight:1,fillOpacity:.1,interactive:false}).addTo(map);
  if(off>300){reach([point]);map.setView(point,off>3000?11:14);return false}
  move(point,true);map.setView(point,off>60?16:18);return true;
 };
 gps.onclick=()=>{
  if(gps.getAttribute('aria-busy'))return;
  gps.setAttribute('aria-busy','true');say('Finding you…');byHand=false;const mine=++hunt;let best;
  const done=()=>{gps.removeAttribute('aria-busy');if(mine!==hunt||!best)return;const off=best.accuracy;
   say(off>300?'We only know roughly where you are, to within '+metres(off)+'. Go outside or near a window and try again, or zoom in and tap your hotel on the map.'
    :'✓ Pin placed, accurate to about '+metres(off)+'.'+(off>25?' Drag it onto your gate if it’s off.':' Drag it if it isn’t on your hotel.'))};
  const closer=n=>{
   if(mine!==hunt||byHand||best.accuracy<=8||n>5)return done();
   say((best.accuracy>300?'Rough position found. ':'Pin placed, accurate to about '+metres(best.accuracy)+'. ')+'Getting more exact…');
   navigator.geolocation.getCurrentPosition(p=>{if(mine===hunt&&!byHand&&p.coords.accuracy<best.accuracy){best=p.coords;shown(best)}closer(n+1)},
    ()=>closer(n+2),{enableHighAccuracy:true,timeout:15000,maximumAge:0});
  };
  position({good:30}).then(({coords:c})=>{if(mine!==hunt)return;best=c;shown(c);closer(0)})
   .catch(e=>{gps.removeAttribute('aria-busy');say(whyNot(e?.why)+' Or zoom in and tap your hotel on the map.')});
 };
 // T120: find the hotel from its address, and place the pin there to start.
 const q=el('place-q'),list=el('place-list'),psay=t=>el('place-say').textContent=t;
 const choose=h=>{const p=L.latLng(h.lat,h.lng);hunt++;ring?.remove();ring=null;map.setView(p,h.zoom);
  if(h.pin){move(p,true);byHand=false;say('✓ '+h.what+'. Zoom in and drag the pin onto your gate if it’s off.')}else say(h.what+'.')};
 const find=async auto=>{
  const v=q.value.trim();if(!v)return psay('Type your street and town first.');
  psay('Looking…');list.hidden=true;
  try{const r=await fetch('/signup/place?q='+encodeURIComponent(v)),j=await r.json();
   if(!r.ok)return psay(j.error||'The search didn’t work. Tap your hotel on the map instead.');
   const ps=j.places||[];
   if(!ps.length)return psay('Not found. Try just the street and the town, or tap your hotel on the map.');
   list.replaceChildren(...ps.map(h=>{const li=document.createElement('li'),b=document.createElement('button');b.type='button';
    b.append(tag(h.what),document.createTextNode(h.label));b.onclick=()=>choose(h);li.append(b);return li}));
   list.hidden=false;psay(ps.length===1?'One place found.':ps.length+' places found. Choose yours.');
   if(auto&&ps[0].pin&&!byHand&&!el('lat').value)choose(ps[0]);
  }catch{psay('The search didn’t work. Tap your hotel on the map instead.')}};
 if(q){el('place-go').onclick=()=>find(false);q.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();find(false)}};
  if(!el('lat').value&&q.value)find(true)}
}
// The visitor and the hotels near them, each marked with how far it is. to(i)
// draws the way to one: a dashed line is straight, and the function it gives
// back swaps in the road when a routing server knows it.
let drawn;
window.drawNear=(me,accuracy,picked)=>{
 drawn?.remove();drawn=L.layerGroup().addTo(map);const layer=drawn;
 map.invalidateSize();
 let list=[],marks=[],line,on;
 const fit=points=>map.fitBounds(points,{padding:tripPad,maxZoom:tripZoom,animate:false}); // squaresAhead in app.js knows these
 const far=(h,now)=>L.divIcon({className:'n-pin'+(now?' on':'')+(h.book?' book':''),html:'<b>'+h.away+'</b>',iconSize:[64,30],iconAnchor:[32,36]});
 if(accuracy>100&&accuracy<2e4)L.circle(me,{radius:accuracy,color:blue,weight:1,fillOpacity:.08,interactive:false}).addTo(layer);
 L.circleMarker(me,{radius:9,color:'#fff',weight:3,fillColor:blue,fillOpacity:1}).bindTooltip('You',{permanent:true,direction:'bottom',offset:[0,8]}).addTo(layer);
 return {
  hotels(all){
   all.slice(list.length).forEach((h,n)=>{const i=list.length+n;h.away||=h.m<950?Math.max(10,Math.round(h.m/10)*10)+' m':(h.m/1000).toFixed(1)+' km';
    marks[i]=L.marker([h.lat,h.lng],{icon:far(h),title:h.name+', '+h.away,alt:h.name+', '+h.away,zIndexOffset:-i}).on('click',()=>picked(i)).addTo(layer)});
   list=all.slice();
  },
  to(i){
   const h=list[i],to=[h.lat,h.lng];
   if(on!==undefined){marks[on].setIcon(far(list[on])).setZIndexOffset(-on).unbindTooltip()}
   on=i;marks[i].setIcon(far(h,true)).setZIndexOffset(1000).bindTooltip(tag(h.name),{permanent:true,direction:'top',offset:[0,-36],className:'n-name-tag'});
   reach([me,to]);fit([me,to]);show();
   line?.remove();const mine=line=L.polyline([me,to],{color:blue,weight:4,dashArray:'6 9'}).addTo(layer);
   return points=>{if(line!==mine)return;const road=points.map(([lng,lat])=>[lat,lng]);mine.setLatLngs(road).setStyle({dashArray:null});fit([me,...road,to])};
  }};
};
if(el('area')){
 const query=new URLSearchParams(location.search),bounds=[];
 const center=query.has('lat')?[Number(query.get('lat')),Number(query.get('lng'))]:null;
 if(center)reach([center]);
 if(mapNode.dataset.lat)map.setView([+mapNode.dataset.lat,+mapNode.dataset.lng],12);
 if(center){map.setView(center,12);L.circle(center,{radius:700,color:blue}).bindTooltip('Around you').addTo(map)}
 document.querySelectorAll('.cards .stay').forEach(node=>{
  const pos=[+node.dataset.lat,+node.dataset.lng],name=node.querySelector('h3').textContent;bounds.push(pos);
  const a=document.createElement('a');a.href=node.querySelector('.book').href;a.textContent=name;
  L.marker(pos,{icon:pinIcon,title:name,alt:name}).addTo(map).bindPopup(a);
 });
 map.invalidateSize();
 if(bounds.length)map.fitBounds(center?[...bounds,center]:bounds,{maxZoom:14,padding:[25,25],animate:false});
 map.on('dragend zoomend',()=>el('area').hidden=false);
 el('area').onclick=()=>{
  const p=map.getCenter();query.set('lat',p.lat.toFixed(2));query.set('lng',p.lng.toFixed(2));
  for(const k of ['q','state','city','page'])query.delete(k);
  location.assign('/find?'+query);
 };
}
