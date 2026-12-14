// Keep precise coordinates out of share links, search history and page URLs.
const nearest=el('closest'), hint=el('hint'), nearButton=el('near');
let tripMap, pins, currentTrip=0;
function locate(){
 if(nearButton.disabled)return;
 const fail=()=>{nearButton.disabled=false;hint.textContent='Location unavailable. Choose a city or search by area.'};
 if(!navigator.geolocation)return fail();
 nearButton.disabled=true;
 hint.textContent='Finding the closest hotel…';
 navigator.geolocation.getCurrentPosition(async ({coords})=>{
  try{
   const start=[coords.latitude,coords.longitude];
   const res=await fetch('/api/closest',{method:'POST',body:new URLSearchParams({lat:start[0].toFixed(6),lng:start[1].toFixed(6)})});
   if(!res.ok)throw Error();
   if(res.status===204){hint.textContent='No hotel listings yet. Try searching by city.';return}
   const results=el('matches');
   results.innerHTML=await res.text();
   bindCards(results);
   const cards=[...results.querySelectorAll('.stay')];
   if(!cards.length)throw Error();
   nearest.hidden=false;
   el('suggested').hidden=true;
   el('explore').classList.add('located');
   hint.textContent='';
   for(const card of cards){
    const button=document.createElement('button');
    button.textContent='Show on map';
    button.onclick=()=>{choose(card,cards,start);nearest.scrollIntoView({block:'start'})};
    card.querySelector('.actions').append(button);
   }
   choose(cards[0],cards,start);
  }catch{fail()}finally{nearButton.disabled=false}
 },fail,{enableHighAccuracy:true,maximumAge:60000,timeout:11000});
}
function choose(card,cards,start){
 const n=++currentTrip;
 const name=card.querySelector('h3').textContent;
 const end=[+card.dataset.lat,+card.dataset.lng];
 const onward=card.querySelector('.book').href;
 el('hotel-name').textContent=name;
 el('hotel-name').href=el('room-link').href=onward;
 nearest.querySelector('small').textContent=card===cards[0]?'NEAREST HOTEL':'SELECTED HOTEL';
 el('navigate').href='https://www.google.com/maps/dir/?'+new URLSearchParams({api:'1',origin:start.join(','),destination:end.join(','),travelmode:'driving'});
 if(!window.L){el('map').hidden=true;el('distance').textContent='Open directions to see your route.';return}
 const node=el('map');
 if(!tripMap){
  tripMap=L.map(node,{scrollWheelZoom:false,attributionControl:false});
  L.control.attribution({prefix:false}).addTo(tripMap);
  const credit=document.createElement('span');credit.textContent=node.dataset.credit;
  L.tileLayer(node.dataset.url,{maxZoom:19,attribution:'<a href="https://www.openstreetmap.org/copyright">© OpenStreetMap contributors</a> '+credit.innerHTML}).addTo(tripMap);
  pins=L.layerGroup().addTo(tripMap);
 }
 const color=getComputedStyle(document.documentElement).getPropertyValue('--brand').trim();
 const lime=getComputedStyle(document.documentElement).getPropertyValue('--lime').trim();
 pins.clearLayers();
 tripMap.invalidateSize();
 const fit=points=>tripMap.fitBounds(points,{padding:[40,45],maxZoom:16});
 fit([start,end]);
 L.circleMarker(start,{radius:9,color,fillColor:lime,fillOpacity:1}).bindTooltip('You',{permanent:true,direction:'bottom'}).addTo(pins);
 const label=document.createElement('strong');label.textContent=name;
 L.marker(end,{title:name}).bindTooltip(label,{direction:'top'}).addTo(pins);
 const line=L.polyline([start,end],{color,weight:4,dashArray:'7 8'}).addTo(pins);
 const meters=tripMap.distance(start,end);
 el('distance').textContent=(meters<1000?Math.round(meters)+' m':(meters/1000).toFixed(1)+' km')+' straight-line distance';
 if(node.dataset.routing!=='true')return;
 fetch('/api/directions',{method:'POST',body:new URLSearchParams({lat:start[0].toFixed(6),lng:start[1].toFixed(6),slug:card.dataset.slug})})
 .then(r=>r.ok?r.json():null).then(route=>{
  if(!route||n!==currentTrip)return;
  const points=route.geometry.coordinates.map(([lng,lat])=>[lat,lng]);
  line.setLatLngs(points).setStyle({dashArray:null});
  fit([start,...points,end]);
  el('distance').textContent=(route.distance/1000).toFixed(1)+' km by road · about '+Math.max(1,Math.round(route.duration/60))+' min';
 }).catch(()=>{});
}
nearButton.addEventListener('click',locate);
locate();
