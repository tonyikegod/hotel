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
let slugTimer;
el('slug')?.addEventListener('input',e=>{
 clearTimeout(slugTimer);const value=e.target.value;
 slugTimer=setTimeout(async()=>{
 try{const r=await fetch('/signup/available?slug='+encodeURIComponent(value));
 if(e.target.value===value)el('available').textContent=await r.json()?'Available':'Unavailable or invalid'}catch{}
 },350);
});
