const version='gethotel-BUILD_ID',root='/platform_web/',assets=['offline.html','app.css','app.js','coast.svg','192.png','512.png'].map(p=>root+p).concat(['/theme.css','/fonts/outfit-latin-500-normal.woff2','/fonts/outfit-latin-400-normal.woff2','/fonts/outfit-latin-600-normal.woff2']);
self.addEventListener('install',event=>event.waitUntil(caches.open(version).then(cache=>cache.addAll(assets))));
self.addEventListener('activate',event=>event.waitUntil(caches.keys().then(keys=>Promise.all(keys.filter(k=>(k.startsWith('gethotel-')||k.startsWith('allhotel-'))&&k!==version).map(k=>caches.delete(k)))).then(()=>clients.claim())));
self.addEventListener('fetch',event=>{
 const r=event.request,u=new URL(r.url);
 if(r.method!=='GET'||u.origin!==location.origin)return;
 if(assets.includes(u.pathname))event.respondWith(caches.open(version).then(c=>c.match(u.pathname)).then(hit=>hit||fetch(r)));
 else if(r.mode==='navigate'&&(['/','/find','/saved','/for-hotels'].includes(u.pathname)||u.pathname.startsWith('/hotels/')))
 event.respondWith(fetch(r).catch(()=>caches.match(root+'offline.html')));
});
