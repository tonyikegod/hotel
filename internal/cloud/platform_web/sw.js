// What this keeps on the device, and for how long (T72):
//  - shell:  this build's own files. Replaced when a new build arrives.
//  - pages:  public directory pages, at most 25 for 7 days, shown only when the
//            network fails or is very slow, under a note saying so.
//  - photos: public hotel photos, at most 80 for 30 days. A photo's name never
//            changes, so a kept one is always right.
// Never kept: hotel booking and payment pages, sign-up, owner, staff and admin
// pages, any API answer, any address holding a position, and map tiles.
const build='BUILD_ID',shell='allhotel-'+build,pages='allhotel-pages-'+build,photos='allhotel-photos';
const files='/platform_web/v/'+build+'/',offline='/platform_web/offline.html';
const assets=[offline,'/fonts/outfit-latin-400-normal.woff2','/fonts/outfit-latin-600-normal.woff2'].concat(['app.css','app.js','coast.svg','logo.webp','favicon.png'].map(p=>files+p));
const day=864e5,SLOW=6000;
self.addEventListener('install',e=>e.waitUntil(caches.open(shell).then(c=>c.addAll(assets)).then(()=>skipWaiting())));
self.addEventListener('activate',e=>e.waitUntil(caches.keys().then(keys=>Promise.all(keys.filter(k=>k.startsWith('allhotel-')&&![shell,pages,photos].includes(k)).map(k=>caches.delete(k)))).then(()=>clients.claim())));

// Put a copy in a cache with the time, then drop what is too old or too many.
async function keep(name,key,res,most,days){
 const head=new Headers(res.headers);head.set('x-kept',Date.now());head.delete('content-encoding');head.delete('content-length');
 const c=await caches.open(name);
 await c.delete(key);
 await c.put(key,new Response(await res.blob(),{status:200,headers:head}));
 const keys=await c.keys();
 const old=await Promise.all(keys.map(async k=>Date.now()-(await c.match(k))?.headers.get('x-kept')>days*day));
 const fresh=keys.filter((k,i)=>!old[i]);
 await Promise.all([...keys.filter((k,i)=>old[i]),...fresh.slice(0,Math.max(0,fresh.length-most))].map(k=>c.delete(k)));
}
async function kept(name,key,days){
 const hit=await (await caches.open(name)).match(key);
 return hit&&Date.now()-hit.headers.get('x-kept')<days*day?hit:undefined;
}
const listing=u=>['/','/find','/saved','/for-hotels','/demo','/contact'].includes(u.pathname)||u.pathname.startsWith('/hotels/')||u.pathname==='/directory'||/^\/directory\/(?!photo\/)/.test(u.pathname);
const placed=u=>u.searchParams.has('lat')||u.searchParams.has('lng');

async function page(event,u){
 u.searchParams.delete('source');u.hash='';
 const key=u.href,saveable=!placed(u);
 const net=fetch(event.request).then(res=>{
  if(res.ok&&!res.redirected&&saveable)event.waitUntil(keep(pages,key,res.clone(),25,7).catch(()=>{}));
  return res;
 });
 event.waitUntil(net.catch(()=>{}));
 const copy=saveable&&await kept(pages,key,7);
 if(!copy)return net.catch(()=>caches.match(offline));
 const slow=new Promise(ok=>setTimeout(ok,SLOW,'slow'));
 const first=await Promise.race([net.catch(()=>'off'),slow]);
 if(first!=='off'&&first!=='slow')return first;
 const when=new Date(+copy.headers.get('x-kept')).toLocaleString('en-NG',{weekday:'short',hour:'numeric',minute:'2-digit',timeZone:'Africa/Lagos'});
 const note='<p class="offbar" role="status" data-saved>'+(first==='off'?'You’re offline.':'Your connection is slow.')+' This page was saved '+when+'. Prices and rooms may have changed. <a href="'+(u.pathname+u.search).replace(/&/g,'&amp;').replace(/"/g,'&quot;')+'">Try again</a></p>';
 const html=(await copy.text()).replace(/<main[^>]*>/,m=>m+note);
 const head=new Headers(copy.headers);head.delete('etag');
 return new Response(html,{headers:head});
}
async function photo(event){
 const key=event.request.url,hit=await kept(photos,key,30);
 if(hit)return hit;
 const res=await fetch(event.request);
 if(res.ok)event.waitUntil(keep(photos,key,res.clone(),80,30).catch(()=>{}));
 return res;
}
self.addEventListener('fetch',event=>{
 const r=event.request,u=new URL(r.url);
 if(r.method!=='GET'||u.origin!==location.origin)return;
 if(assets.includes(u.pathname)||u.pathname.startsWith(files))
  event.respondWith(caches.open(shell).then(async c=>{
   const hit=await c.match(u.pathname);if(hit)return hit;
   const res=await fetch(r);if(res.ok)event.waitUntil(c.put(u.pathname,res.clone()));return res;
  }));
 else if(/^\/h\/[a-z0-9-]+\/media\/[^/]+\.jpg$/.test(u.pathname))event.respondWith(photo(event));
 else if(r.mode==='navigate'&&listing(u))event.respondWith(page(event,u));
});
