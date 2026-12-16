// Loaded by app.js once someone is about to see a map, and by the sign-up's
// map pin step.
const mapNode=el('map'),map=L.map(mapNode,{attributionControl:false,scrollWheelZoom:false}).setView([9,8],5);
L.control.attribution({prefix:false}).addTo(map);
const credit=document.createElement('span');
credit.textContent=mapNode.dataset.credit;
L.tileLayer(mapNode.dataset.tiles,{maxZoom:19,attribution:'<a href="https://www.openstreetmap.org/copyright">© OpenStreetMap contributors</a> '+credit.innerHTML}).addTo(map);
const blue=getComputedStyle(document.body).getPropertyValue('--blue').trim();
const tag=text=>{const b=document.createElement('strong');b.textContent=text;return b};
window.sizeMap=()=>map.invalidateSize();
if(el('gps')){
 let pin;
 function move(point){
  if(!pin)pin=L.marker(point,{draggable:true,title:'Your hotel'}).addTo(map).on('dragend',()=>move(pin.getLatLng()));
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
 const to=[h.lat,h.lng],fit=points=>map.fitBounds(points,{padding:[36,44],maxZoom:16,animate:false});
 fit([me,to]);
 L.circleMarker(me,{radius:9,color:'#fff',weight:3,fillColor:blue,fillOpacity:1}).bindTooltip('You',{permanent:true,direction:'bottom',offset:[0,8]}).addTo(map);
 L.marker(to,{title:h.name,alt:h.name}).bindTooltip(tag(h.name),{permanent:true,direction:'top',offset:[-15,-12]}).addTo(map);
 const line=L.polyline([me,to],{color:blue,weight:4,dashArray:'6 9'}).addTo(map);
 return points=>{const road=points.map(([lng,lat])=>[lat,lng]);line.setLatLngs(road).setStyle({dashArray:null});fit([me,...road,to])};
};
if(el('area')){
 const query=new URLSearchParams(location.search),bounds=[];
 const center=query.has('lat')?[Number(query.get('lat')),Number(query.get('lng'))]:null;
 if(mapNode.dataset.lat)map.setView([+mapNode.dataset.lat,+mapNode.dataset.lng],12);
 if(center){map.setView(center,12);L.circle(center,{radius:700,color:blue}).bindTooltip('Around you').addTo(map)}
 document.querySelectorAll('.cards .stay').forEach(node=>{
  const pos=[+node.dataset.lat,+node.dataset.lng],name=node.querySelector('h3').textContent;bounds.push(pos);
  const a=document.createElement('a');a.href=node.querySelector('.book').href;a.textContent=name;
  L.marker(pos,{title:name,alt:name}).addTo(map).bindPopup(a);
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
