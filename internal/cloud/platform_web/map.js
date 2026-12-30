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
 let pin,ring,byHand=false,hunt=0,stopWatch=null,lastAcc=0;
 // T144: how the pin got there, as evidence for the person who checks (never proof).
 const how=document.querySelector('[name=how]'),acc=document.querySelector('[name=acc]');
 const said=(w,m)=>{if(how)how.value=w;if(acc)acc.value=m?String(Math.ceil(m)):''};
 const gps=el('gps'),lat=el('lat'),lng=el('lng'),link=document.querySelector('[name=link]'),say=t=>el('accuracy').textContent=t;
 const gpsLabel=el('gps-label'),accept=el('gps-accept');
 const metres=m=>m<950?Math.ceil(m)+' m':(m/1000).toFixed(1)+' km';
 const hasPin=()=>lat.value!==''&&lng.value!=='';
 function stopGPS(){
  hunt++;
  if(stopWatch){stopWatch();stopWatch=null}
  gps.removeAttribute('aria-busy');gpsLabel.textContent='Use my current location';
  accept.hidden=true;
 }
 function move(point,auto){
  reach([point]);
  if(!pin)pin=L.marker(point,{icon:pinIcon,draggable:true,title:'Your hotel'}).addTo(map).on('dragstart',()=>{byHand=true;stopGPS()}).on('dragend',()=>move(pin.getLatLng()));
  pin.setLatLng(point);
  lat.value=point.lat.toFixed(6);lng.value=point.lng.toFixed(6);
  link.value='';
  if(!auto){byHand=true;stopGPS();ring?.remove();ring=null;said('hand');say('Pin placed manually. Check that it is on your hotel entrance.')}
 }
 if(hasPin()){const point=L.latLng(+lat.value,+lng.value);move(point);map.setView(point,16)}
 else if(mapNode.dataset.start)map.setView([+mapNode.dataset.lat,+mapNode.dataset.lng],+mapNode.dataset.start); // the hotel's town (T144)
 map.on('click',e=>move(e.latlng));
 // Typing a position or pasting a map link must also win over late GPS fixes.
 for(const input of [lat,lng,link])input.addEventListener('input',()=>{
  byHand=true;stopGPS();ring?.remove();ring=null;said('typed');say('Using your entered position. Check the numbers or link before continuing.');
 });
 // Hotel registration needs a fresh fix, not the visitor-search cached fallback.
 // Only a fix within 20 m is automatically placed. Rougher fixes stay as a
 // blue search area until explicitly accepted or the owner taps the entrance.
 const TARGET=10,GOOD=20,MAX_ACCEPT=100;
 const showCircle=c=>{
  const point=L.latLng(c.latitude,c.longitude),off=c.accuracy;lastAcc=off;
  reach([point]);ring?.remove();
  ring=L.circle(point,{radius:off,color:'#1d4ed8',weight:1,fillOpacity:.1,interactive:false}).addTo(map);
  map.setView(point,off>3000?11:off>300?14:off>60?16:18);
  return point;
 };
 gps.onclick=()=>{
  if(stopWatch){stopGPS();ring?.remove();ring=null;say('Location search stopped. '+(hasPin()?'Your existing pin was kept.':'Tap your hotel on the map or try again.'));return}
  stopGPS();ring?.remove();ring=null;
  if(!window.isSecureContext){say(whyNot('insecure'));return}
  const geo=navigator.geolocation;
  if(!geo||typeof geo.watchPosition!=='function'){say(whyNot('missing')+' Tap your hotel on the map instead.');return}
  byHand=false;const mine=hunt;let best,watchID,timer,why='timeout';
  const started=Date.now();
  const active=()=>mine===hunt;
  gps.setAttribute('aria-busy','true');gpsLabel.textContent='Cancel location search';
  say('Allow precise location when asked. Finding your hotel entrance…');
  stopWatch=()=>{clearTimeout(timer);if(watchID!==undefined)geo.clearWatch(watchID)};
  const finish=()=>{
   if(!active())return;
   stopGPS();
   if(!best){say(whyNot(why)+' Or tap your hotel on the map.');return}
   const off=best.accuracy;
   if(off<=GOOD){
    move(showCircle(best),true);said('phone',lastAcc);
    say('Location found · within about '+metres(off)+'. Check that the pin is on your hotel entrance.');
   }else if(off<=MAX_ACCEPT){
    const token=hunt;
    accept.hidden=false;
    accept.onclick=()=>{
     if(token!==hunt)return;
     accept.hidden=true;move(showCircle(best),true);said('phone',lastAcc);
     say('Approximate position · within about '+metres(off)+'. Drag the pin onto your hotel entrance if needed.');
    };
    say('Location is still approximate (about '+metres(off)+'). '+(hasPin()?'Your existing pin was kept. ':'')+'Try again, tap the hotel entrance, or use this approximate position.');
   }else{
    say('Location is too rough (about '+metres(off)+'). '+(hasPin()?'Your existing pin was kept. ':'')+'Turn on Precise location, move outside and try again, or tap your hotel entrance.');
   }
  };
  timer=setTimeout(finish,45000);
  try{
   watchID=geo.watchPosition(p=>{
    if(!active())return;
    const c=p.coords;
    if(!c||!Number.isFinite(p.timestamp)||p.timestamp<started-5000||p.timestamp>Date.now()+5000||
      !Number.isFinite(c.latitude)||!Number.isFinite(c.longitude)||!Number.isFinite(c.accuracy)||
      Math.abs(c.latitude)>90||Math.abs(c.longitude)>180||c.accuracy<=0)return;
    if(best&&c.accuracy>=best.accuracy)return;
    best=c;showCircle(c);
    if(c.accuracy<=TARGET){finish();return}
    say('Getting a more precise position · currently about '+metres(c.accuracy)+'. You can move outside or tap your hotel entrance.');
   },e=>{
    if(!active())return;
    why=e.code===1?'denied':e.code===2?'unavailable':'timeout';
    if(e.code===1){stopGPS();ring?.remove();ring=null;say(whyNot(why)+' Or tap your hotel on the map.');return}
    say('Still looking for a precise position. '+whyNot(why));
   },{enableHighAccuracy:true,maximumAge:0,timeout:20000});
   if(!active()&&watchID!==undefined)geo.clearWatch(watchID);
  }catch{why='unavailable';finish()}
 };
 window.addEventListener('pagehide',stopGPS);
 map.on('dragstart',()=>{if(stopWatch){byHand=true;stopGPS();say('Location search stopped. Tap your hotel entrance to place the pin.')}});
 gps.closest('form')?.addEventListener('submit',e=>{
  if(e.submitter?.name!=='back'&&stopWatch&&!hasPin()&&!link.value.trim()){
   e.preventDefault();say('Wait for a precise location, or tap your hotel on the map.');return
  }
  stopGPS();
 });
 // T120: find the hotel from its address, and place the pin there to start.
 const q=el('place-q'),list=el('place-list'),psay=t=>el('place-say').textContent=t;
 const choose=h=>{const p=L.latLng(h.lat,h.lng);stopGPS();ring?.remove();ring=null;reach([p]);map.setView(p,h.zoom);
  if(h.pin){move(p,true);said('search');byHand=false;say('✓ '+h.what+'. Zoom in and drag the pin onto your gate if it’s off.')}else say(h.what+'.')};
 const find=async auto=>{
  const v=q.value.trim(),requestHunt=hunt;if(!v)return psay('Type your street and town first.');
  psay('Looking…');list.hidden=true;
  try{const r=await fetch('/signup/place?q='+encodeURIComponent(v)),j=await r.json();
   if(!r.ok)return psay(j.error||'The search didn’t work. Tap your hotel on the map instead.');
   const ps=j.places||[];
   if(!ps.length)return psay('Not found. Try just the street and the town, or tap your hotel on the map.');
   list.replaceChildren(...ps.map(h=>{const li=document.createElement('li'),b=document.createElement('button');b.type='button';
    b.append(tag(h.what),document.createTextNode(h.label));b.onclick=()=>choose(h);li.append(b);return li}));
   list.hidden=false;psay(ps.length===1?'One place found.':ps.length+' places found. Choose yours.');
   if(auto&&ps[0].pin&&requestHunt===hunt&&!stopWatch&&!byHand&&!hasPin()&&!link.value.trim())choose(ps[0]);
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
  const full=node.querySelector('.chip.out'),facts=node.querySelector('.facts'),rate=full?'Sold out':facts.querySelector('strong')?.textContent;
  const label=rate?name+', '+(full?'sold out on your dates':facts.textContent.replace(/\s+/g,' ').trim()):name;
  const icon=rate?L.divIcon({className:full?'rate-pin out':'rate-pin',html:tag(rate),iconSize:[98,36],iconAnchor:[49,36]}):pinIcon;
  const marker=L.marker(pos,{icon,title:label,alt:label}).addTo(map).bindPopup(a);
  marker.on('popupopen',()=>node.classList.add('on-map')).on('popupclose',()=>node.classList.remove('on-map'));
  node.addEventListener('focusin',()=>marker.setZIndexOffset(1000));
  node.addEventListener('focusout',()=>marker.setZIndexOffset(0));
 });
 map.invalidateSize();
 if(bounds.length)map.fitBounds(center?[...bounds,center]:bounds,{maxZoom:14,padding:[25,25],animate:false});
 map.on('dragend zoomend',()=>el('area').hidden=false);
 el('area').onclick=()=>{
  const p=map.getCenter();query.set('lat',p.lat.toFixed(2));query.set('lng',p.lng.toFixed(2));
  // Search the enclosing circle, using the same coarse centre as the URL.
  const c=L.latLng(+query.get('lat'),+query.get('lng')),b=map.getBounds();
  const metres=Math.max(...[b.getNorthEast(),b.getSouthWest(),b.getNorthWest(),b.getSouthEast()].map(x=>c.distanceTo(x)));
  query.set('km',Math.min(2000,Math.max(0.1,Math.ceil(metres/100)/10)));
  for(const k of ['q','state','city','page'])query.delete(k);
  location.assign('/find?'+query);
 };
}
