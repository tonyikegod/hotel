// "Data and storage" on the Saved page (T238): what this phone keeps, a way to
// throw it away, and pages that use less data. Saved hotels are never touched.
(()=>{
const box=el('device'),said=el('device-said');if(!box)return;
const some=(n,one)=>n+' '+one+(n===1?'':'s');
const ours=async()=>window.caches?(await caches.keys()).filter(k=>k.startsWith('allhotel-pages-')||k==='allhotel-photos'):[];
async function count(){
 let pages=0,photos=0;
 for(const k of await ours()){const n=(await(await caches.open(k)).keys()).length;k==='allhotel-photos'?photos+=n:pages+=n}
 el('device-kept').textContent=pages+photos?'Kept on this device for a slow or lost connection: '+some(pages,'page')+' and '+some(photos,'photo')+'.':'No pages or photos are kept on this device.';
 el('device-clear').disabled=!(pages+photos);
}
const drop=async which=>{for(const k of await ours())if(!which||k.startsWith(which))await caches.delete(k)};
el('device-clear').onclick=async()=>{
 try{await drop();await count();said.textContent='Cleared.'}catch{said.textContent='That didn’t work. Please try again.'}
};
el('lite').onchange=async e=>{
 const on=e.target.checked;
 document.cookie='lite='+(on?1:0)+';path=/;samesite=lax;max-age=31536000'+(location.protocol==='https:'?';secure':'');
 document.body.classList.toggle('lite',on);
 try{await drop('allhotel-pages-');await count()}catch{} // kept pages were made for the other choice
 said.textContent=on?'Done. Pages now use less data.':'Done. Pages show full-size photos and maps again.';
};
count().catch(()=>el('device-kept').textContent='This browser doesn’t let us see what it keeps.');
})();
