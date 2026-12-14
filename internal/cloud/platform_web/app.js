const el=id=>document.getElementById(id);
if('serviceWorker' in navigator)navigator.serviceWorker.register('/sw.js');
let promptInstall;
const install=el('install');
if(install){
 addEventListener('beforeinstallprompt',e=>{e.preventDefault();promptInstall=e;install.hidden=false});
 if(/iPhone|iPad|iPod/.test(navigator.userAgent)&&!navigator.standalone)install.hidden=false;
 install.onclick=async()=>{if(!promptInstall)return alert('Tap Share → Add to Home Screen');await promptInstall.prompt();install.hidden=true;promptInstall=null};
}
if(!el('closest'))el('near')?.addEventListener('click',()=>{
 const fail=()=>el('hint').textContent='Location unavailable. Choose a city or search by area.';
 if(!navigator.geolocation)return fail();
 el('hint').textContent='Finding your location…';
 navigator.geolocation.getCurrentPosition(({coords:c})=>location.assign('/find?lat='+c.latitude.toFixed(2)+'&lng='+c.longitude.toFixed(2)),fail,{timeout:10000});
});
let slugTimer;
function previewSlug(){
 const input=el('slug');
 if(input){input.value=input.value.toLowerCase();el('preview').textContent=(input.value||'firsthotel')+'.gethotel.ng'}
}
previewSlug();
el('slug')?.addEventListener('input',e=>{
 previewSlug();clearTimeout(slugTimer);const value=e.target.value;
 slugTimer=setTimeout(async()=>{
 try{const r=await fetch('/signup/available?slug='+encodeURIComponent(value));
 if(e.target.value===value)el('available').textContent=await r.json()?'Available':'Unavailable or invalid'}catch{}
 },350);
});
function readList(k){try{return JSON.parse(localStorage.getItem(k)||'[]')}catch{return []}}
function saveList(k,v){try{localStorage.setItem(k,JSON.stringify(v.slice(0,50)))}catch{}}
function paint(k){
 const box=el(k);if(!box)return;
 box.replaceChildren();
 for(const item of readList(k)){
  if(!/^\/(h\/[a-z0-9-]+\/|find\?q=)/.test(item.path))continue;
  const row=document.createElement('article'),a=document.createElement('a');
  a.href=item.path;a.textContent=item.title;row.append(a);box.append(row);
  const del=document.createElement('button');del.textContent='Remove';del.onclick=()=>{saveList(k,readList(k).filter(x=>x.path!==item.path));paint(k)};row.append(' ',del);
 }
 if(!box.childElementCount)box.textContent='Nothing here yet.';
}
const term=new URLSearchParams(location.search).get('q');
if(term&&location.pathname==='/find')saveList('recent',[{title:term,path:'/find?q='+encodeURIComponent(term)},...readList('recent').filter(x=>x.title!==term)].slice(0,8));
paint('saved');paint('recent');
function bindCards(container){container.querySelectorAll('.stay').forEach(node=>{
 const btn=node.querySelector('.save'),share=node.querySelector('.share'),path=share.dataset.url,title=node.querySelector('h3').textContent;
 const active=()=>readList('saved').some(x=>x.path===path);
 const label=()=>btn.textContent=active()?'♥ Saved':'♡ Save';label();
 btn.onclick=()=>{saveList('saved',active()?readList('saved').filter(x=>x.path!==path):[{title,path},...readList('saved')]);label()};
 const url=share.dataset.canonical||location.origin+path;share.href='https://wa.me/?text='+encodeURIComponent(url);
 if(navigator.share)share.onclick=e=>{e.preventDefault();navigator.share({title,url}).catch(()=>{})};
});
}
bindCards(document);
document.addEventListener('click',event=>{
 const link=event.target.closest('.stay a');if(!link)return;
 const action=link.matches('.book')?'card':link.textContent.trim().toLowerCase();
 if(['card','call','whatsapp','directions'].includes(action))navigator.sendBeacon?.('/api/tap/'+link.closest('.stay').dataset.slug+'/'+action);
});
