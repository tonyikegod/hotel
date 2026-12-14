const el=id=>document.getElementById(id);
if('serviceWorker' in navigator)navigator.serviceWorker.register('/sw.js');
let promptInstall;
const install=el('install');
if(install){
 addEventListener('beforeinstallprompt',e=>{e.preventDefault();promptInstall=e;install.hidden=false});
 if(/iPhone|iPad|iPod/.test(navigator.userAgent)&&!navigator.standalone)install.hidden=false;
 install.onclick=async()=>{if(!promptInstall)return alert('Tap Share → Add to Home Screen');await promptInstall.prompt();install.hidden=true;promptInstall=null};
}
el('near')?.addEventListener('click',()=>{
 const fail=()=>el('hint').textContent='Location unavailable. Choose a city or search by area.';
 if(!navigator.geolocation)return fail();
 el('hint').textContent='Finding your location…';
 navigator.geolocation.getCurrentPosition(({coords:c})=>location.assign('/find?lat='+c.latitude.toFixed(2)+'&lng='+c.longitude.toFixed(2)),fail,{timeout:10000});
});
let slugTimer,nameTimer,slugTyped=!!el('slug')?.value;
const brand=()=>el('available')?.dataset.brand||'';
el('slug')?.addEventListener('input',e=>{
 slugTyped=true;clearTimeout(slugTimer);const value=e.target.value;
 slugTimer=setTimeout(async()=>{
 try{const r=await fetch('/signup/available?slug='+encodeURIComponent(value));
 if(e.target.value===value)el('available').textContent=await r.json()?'Available: '+value+'.'+brand():'Taken or not allowed: use letters and numbers'}catch{}
 },350);
});
// T65: the web address follows the hotel's name ("First Hotel" → firsthotel)
// until the owner types their own.
el('hotelname')?.addEventListener('input',e=>{
 if(slugTyped)return;
 clearTimeout(nameTimer);const value=e.target.value;
 nameTimer=setTimeout(async()=>{
 try{const r=await(await fetch('/signup/suggest?name='+encodeURIComponent(value))).json();
 if(!slugTyped&&e.target.value===value&&r.slug){el('slug').value=r.slug;el('available').textContent='Your address: '+r.address}}catch{}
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
document.querySelectorAll('.stay').forEach(node=>{
 const btn=node.querySelector('.save'),share=node.querySelector('.share'),path=share.dataset.url,title=node.querySelector('h3').textContent;
 const active=()=>readList('saved').some(x=>x.path===path);
 const label=()=>btn.textContent=active()?'♥ Saved':'♡ Save';label();
 btn.onclick=()=>{saveList('saved',active()?readList('saved').filter(x=>x.path!==path):[{title,path},...readList('saved')]);label()};
 const url=share.dataset.link||location.origin+path;share.href='https://wa.me/?text='+encodeURIComponent(url);
 if(navigator.share)share.onclick=e=>{e.preventDefault();navigator.share({title,url}).catch(()=>{})};
});
if(location.pathname==='/'&&navigator.permissions)navigator.permissions.query({name:'geolocation'}).then(p=>{if(p.state==='granted'&&performance.getEntriesByType('navigation')[0]?.type!=='back_forward')el('near')?.click()}).catch(()=>{});
document.addEventListener('click',event=>{
 const link=event.target.closest('.stay a');if(!link)return;
 const action=link.matches('.book')?'card':link.textContent.trim().toLowerCase();
 if(['card','call','whatsapp','directions'].includes(action))navigator.sendBeacon?.('/api/tap/'+link.closest('.stay').dataset.slug+'/'+action);
});

// T70: long lists show one page at a time, with Previous and Next.
document.querySelectorAll('.pager').forEach(p=>{
 const items=[...p.querySelectorAll('.citygrid>a')],size=+p.dataset.size||12,pages=Math.ceil(items.length/size);
 if(pages<2)return;
 const nav=p.querySelector('.pages'),count=nav.querySelector('.count'),prev=nav.querySelector('.prev'),next=nav.querySelector('.next');
 let page=0;
 const show=()=>{items.forEach((a,i)=>a.hidden=Math.floor(i/size)!==page);count.textContent='Page '+(page+1)+' of '+pages;prev.disabled=page===0;next.disabled=page===pages-1};
 prev.onclick=()=>{if(page>0){page--;show()}};
 next.onclick=()=>{if(page<pages-1){page++;show()}};
 nav.hidden=false;show();
});
