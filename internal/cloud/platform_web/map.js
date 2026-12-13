const mapNode=el('map'),map=L.map(mapNode,{attributionControl:false}).setView([9,8],5);
L.control.attribution({prefix:false}).addTo(map);
const credit=document.createElement('span');
credit.textContent=mapNode.dataset.credit;
L.tileLayer(mapNode.dataset.url,{maxZoom:19,attribution:'<a href="https://www.openstreetmap.org/copyright">© OpenStreetMap contributors</a> '+credit.innerHTML}).addTo(map);
if(el('gps')){
 let pin;
 function move(point){
  if(!pin)pin=L.marker(point,{draggable:true}).addTo(map).on('dragend',()=>move(pin.getLatLng()));
  pin.setLatLng(point);
  el('lat').value=point.lat.toFixed(6);el('lng').value=point.lng.toFixed(6);
  document.querySelector('[name=link]').value='';
 }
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
