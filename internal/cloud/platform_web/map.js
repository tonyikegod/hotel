const mapNode=el('map'),map=L.map(mapNode,{attributionControl:false}).setView([9,8],5);
L.control.attribution({prefix:false}).addTo(map);
const credit=document.createElement('span');
credit.textContent=mapNode.dataset.credit;
L.tileLayer(mapNode.dataset.tiles,{maxZoom:19,attribution:'<a href="https://www.openstreetmap.org/copyright">© OpenStreetMap contributors</a> '+credit.innerHTML}).addTo(map);
if(el('gps')){
 let pin;
 function move(point){
  if(!pin)pin=L.marker(point,{draggable:true}).addTo(map).on('dragend',()=>move(pin.getLatLng()));
  pin.setLatLng(point);
  el('lat').value=point.lat.toFixed(6);el('lng').value=point.lng.toFixed(6);
  document.querySelector('[name=link]').value='';
 }
 if(el('lat').value&&el('lng').value){const point=L.latLng(+el('lat').value,+el('lng').value);move(point);map.setView(point,16)}
 map.on('click',e=>move(e.latlng));
 el('gps').onclick=()=>{
  const fail=()=>el('accuracy').textContent='GPS unavailable. Tap the map or enter coordinates.';
  if(!navigator.geolocation)return fail();
  navigator.geolocation.getCurrentPosition(({coords:c})=>{
   const point=L.latLng(c.latitude,c.longitude);move(point);map.setView(point,17);
   el('accuracy').textContent='Accurate to about '+Math.round(c.accuracy)+' m';
  },fail,{enableHighAccuracy:true,timeout:15000});
 };
}
if(el('area')){
 const query=new URLSearchParams(location.search),bounds=[];
 const center=query.has('lat')?[Number(query.get('lat')),Number(query.get('lng'))]:null;
 if(mapNode.dataset.lat)map.setView([+mapNode.dataset.lat,+mapNode.dataset.lng],12);
 if(center){map.setView(center,12);L.circle(center,{radius:600}).addTo(map)}
 document.querySelectorAll('.stay').forEach(node=>{
  const pos=[+node.dataset.lat,+node.dataset.lng];bounds.push(pos);
  const a=document.createElement('a');a.href=node.querySelector('.book').href;a.textContent=node.querySelector('h3').textContent;
  L.marker(pos).addTo(map).bindPopup(a);
 });
 if(bounds.length)map.fitBounds(center?[...bounds,center]:bounds,{maxZoom:14,padding:[25,25]});
 map.on('moveend',()=>el('area').hidden=false);
 el('area').onclick=()=>{
  const p=map.getCenter();query.set('lat',p.lat.toFixed(2));query.set('lng',p.lng.toFixed(2));
  for(const k of ['q','state','city'])query.delete(k);
  location.assign('/find?'+query);
 };
 el('toggle').onclick=()=>{const box=mapNode.parentElement;box.hidden=!box.hidden;if(!box.hidden)map.invalidateSize()};
}
