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
if(!el('nearest'))setTimeout(show); // the home page waits for drawTrip
const blue=getComputedStyle(document.body).getPropertyValue('--blue').trim();
const tag=text=>{const b=document.createElement('strong');b.textContent=text;return b};
window.sizeMap=()=>map.invalidateSize();
if(el('gps')){
 let pin;
 function move(point){
  reach([point]);
  if(!pin)pin=L.marker(point,{icon:pinIcon,draggable:true,title:'Your hotel'}).addTo(map).on('dragend',()=>move(pin.getLatLng()));
  pin.setLatLng(point);
  el('lat').value=point.lat.toFixed(6);el('lng').value=point.lng.toFixed(6);
  document.querySelector('[name=link]').value='';
  el('accuracy').textContent='✓ Pin placed. Drag it if it isn’t on your hotel.';
 }
 if(el('lat').value&&el('lng').value){const point=L.latLng(+el('lat').value,+el('lng').value);move(point);map.setView(point,16)}
 map.on('click',e=>move(e.latlng));
 const gps=el('gps');
 gps.onclick=()=>{
  const fail=()=>{gps.removeAttribute('aria-busy');el('accuracy').textContent='We couldn’t find where you are. Zoom in and tap your hotel on the map instead.'};
  if(!navigator.geolocation)return fail();
  gps.setAttribute('aria-busy','true');el('accuracy').textContent='Finding you…';
  navigator.geolocation.getCurrentPosition(({coords:c})=>{
   gps.removeAttribute('aria-busy');
   const point=L.latLng(c.latitude,c.longitude);move(point);map.setView(point,17);
   el('accuracy').textContent='✓ Pin placed, accurate to about '+Math.round(c.accuracy)+' m. Drag it if it isn’t on your hotel.';
  },fail,{enableHighAccuracy:true,timeout:15000});
 };
}
// The visitor and the nearest hotel. The dashed line is straight; the answer
// is a function that swaps in the road when a routing server knows it.
window.drawTrip=(me,h)=>{
 map.invalidateSize();
 const to=[h.lat,h.lng],fit=points=>map.fitBounds(points,{padding:tripPad,maxZoom:tripZoom,animate:false}); // squaresAhead in app.js knows these
 reach([me,to]);fit([me,to]);show();
 L.circleMarker(me,{radius:9,color:'#fff',weight:3,fillColor:blue,fillOpacity:1}).bindTooltip('You',{permanent:true,direction:'bottom',offset:[0,8]}).addTo(map);
 L.marker(to,{icon:pinIcon,title:h.name,alt:h.name}).bindTooltip(tag(h.name),{permanent:true,direction:'top'}).addTo(map);
 const line=L.polyline([me,to],{color:blue,weight:4,dashArray:'6 9'}).addTo(map);
 return points=>{const road=points.map(([lng,lat])=>[lat,lng]);line.setLatLngs(road).setStyle({dashArray:null});fit([me,...road,to])};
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
