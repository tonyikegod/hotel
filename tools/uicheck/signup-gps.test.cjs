// Signup GPS regression tests: run with node --test tools/uicheck/signup-gps.test.cjs.
// No network or real location access. Execute the production map script with
// controlled browser location callbacks, clocks and Leaflet interactions.
const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const source=fs.readFileSync(path.join(__dirname,'../../internal/cloud/platform_web/map.js'),'utf8');
function setup({secure=true,existing=false,withGeo=true}={}){
 const nodes={},mapEvents={},callbacks=[],cleared=[],timers=new Map();
 let timerID=0,formSubmit,marker;
 function node(name){
  const attrs={},events={};
  return nodes[name]??= {value:'',hidden:true,textContent:'',dataset:{credit:'',tiles:''},events,
    setAttribute(k,v){attrs[k]=v},removeAttribute(k){delete attrs[k]},getAttribute(k){return attrs[k]},
    addEventListener(k,v){events[k]=v},closest(){return {addEventListener(k,v){formSubmit=v}}}};
 }
 for(const id of ['map','gps','gps-label','accuracy','gps-accept','lat','lng','link'])node(id);
 if(existing){node('lat').value='5.100000';node('lng').value='6.100000'}
 const map={setView(){return this},setMaxBounds(){return this},setMinZoom(){return this},removeLayer(){},on(k,v){mapEvents[k]=v;return this}};
 const layer=()=>({addTo(){return this},remove(){}});
 const L={map:()=>map,control:{attribution:layer},tileLayer:layer,icon:()=>({}),latLng:(lat,lng)=>({lat,lng}),
  circle:layer,marker(p){let position=p;const events={};marker={...layer(),events,on(k,v){events[k]=v;return this},setLatLng(p){position=p},getLatLng(){return position}};return marker}};
 const geo={watchPosition(ok,no,options){callbacks.push({ok,no,options});return callbacks.length-1},clearWatch(id){cleared.push(id)}};
 const page={isSecureContext:secure,addEventListener(){}};
 const context={el:id=>nodes[id]||null,L,window:page,navigator:{geolocation:withGeo?geo:undefined},
  document:{createElement:()=>({innerHTML:''}),body:{},querySelector:()=>node('link')},
  getComputedStyle:()=>({getPropertyValue:()=>''}),whyNot:s=>s,Date,
  setTimeout(fn,ms){timers.set(++timerID,{fn,ms});return timerID},clearTimeout(id){timers.delete(id)}};
 vm.runInNewContext(source,context);
 const fix=(accuracy,{i=callbacks.length-1,age=0,lat=5.5167,lng=5.75}={})=>callbacks[i].ok({coords:{latitude:lat,longitude:lng,accuracy},timestamp:Date.now()-age});
 const timeout=()=>{for(const [id,t] of [...timers])if(t.ms===45000){timers.delete(id);t.fn()}};
 return {nodes,callbacks,cleared,fix,timeout,mapEvents,start:()=>nodes.gps.onclick(),get marker(){return marker},submit(name){let prevented=false;formSubmit({submitter:{name},preventDefault(){prevented=true}});return prevented}};
}
test('fresh high-accuracy GPS, best fix wins and watch stops',()=>{
 const x=setup();x.start();const opts=x.callbacks[0].options;
 assert.equal(opts.enableHighAccuracy,true);assert.equal(opts.maximumAge,0);
 x.fix(2500);assert.equal(x.nodes.lat.value,'');x.fix(60);x.fix(8);
 assert.equal(x.nodes.lat.value,'5.516700');assert.equal(x.nodes.lng.value,'5.750000');assert.deepEqual(x.cleared,[0]);
 x.fix(4,{lat:9});assert.equal(x.nodes.lat.value,'5.516700');
});
test('stale and invalid fixes never become hotel coordinates',()=>{
 const x=setup();x.start();x.fix(5,{age:60000});x.fix(5,{lat:NaN});x.fix(-1);x.timeout();
 assert.equal(x.nodes.lat.value,'');assert.equal(x.nodes['gps-accept'].hidden,true);
});
test('moderately rough location requires explicit acceptance',()=>{
 const x=setup();x.start();x.fix(65);x.timeout();assert.equal(x.nodes.lat.value,'');
 assert.equal(x.nodes['gps-accept'].hidden,false);x.nodes['gps-accept'].onclick();
 assert.equal(x.nodes.lat.value,'5.516700');assert.match(x.nodes.accuracy.textContent,/Approximate/);
});
test('very rough location does not replace a saved pin',()=>{
 const x=setup({existing:true});x.start();x.fix(500);x.timeout();
 assert.equal(x.nodes.lat.value,'5.100000');assert.equal(x.nodes['gps-accept'].hidden,true);
});
test('manual map selection cancels GPS and ignores callbacks',()=>{
 const x=setup();x.start();x.mapEvents.click({latlng:{lat:6.1,lng:7.2}});x.fix(6);
 assert.equal(x.nodes.lat.value,'6.100000');assert.deepEqual(x.cleared,[0]);assert.equal(x.nodes.gps.getAttribute('aria-busy'),undefined);
});
test('cancel and retry are independent; old fix cannot replace new one',()=>{
 const x=setup();x.start();x.start();x.start();x.fix(4,{i:0,lat:9});assert.equal(x.nodes.lat.value,'');x.fix(9);
 assert.equal(x.nodes.lat.value,'5.516700');assert.deepEqual(x.cleared,[0,1]);
});
test('permission denial and unsupported browsers offer manual fallback',()=>{
 const x=setup();x.start();x.callbacks[0].no({code:1});assert.match(x.nodes.accuracy.textContent,/denied/);assert.deepEqual(x.cleared,[0]);
 const y=setup({secure:false});y.start();assert.equal(y.callbacks.length,0);
 const z=setup({withGeo:false});z.start();assert.match(z.nodes.accuracy.textContent,/missing/);
});
test('typing coordinates wins; back navigation is never blocked',()=>{
 const x=setup();x.start();assert.equal(x.submit('next'),true);assert.equal(x.submit('back'),false);
 const y=setup();y.start();y.nodes.lat.value='6.33';y.nodes.lat.events.input();y.fix(5);
 assert.equal(y.nodes.lat.value,'6.33');
});
