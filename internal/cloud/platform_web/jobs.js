// The form for people looking for work (T184). Everything here only helps:
// the server checks the same things again, and the form works without it.
// - Towns: as the town is typed, towns of the chosen state we know of are offered.
// - Number and email: a plain line under the box as soon as it looks wrong,
//   and "Did you mean …@gmail.com?" for a common slip.
// - What is typed stays in this tab if the page is reloaded or left by mistake.
// - The button says it is sending and can't be pressed twice.
(()=>{
 const f=document.querySelector('form[action="/jobs/post"]');if(!f)return;
 const $=n=>f.elements[n],btn=f.querySelector('button'),key='jobpost';
 const note=(box,text,fix)=>{
  let n=box.parentElement.querySelector('.jx-check');
  if(!text){n?.remove();box.removeAttribute('aria-invalid');return}
  if(!n){n=document.createElement('small');n.className='jx-check';n.setAttribute('aria-live','polite');box.after(n)}
  n.textContent=text;box.setAttribute('aria-invalid','true');
  if(fix){const a=document.createElement('button');a.type='button';a.className='jx-fix';a.textContent='Use '+fix;a.onclick=()=>{box.value=fix;note(box);save()};n.append(' ',a)}
 };
 // Number: as the server reads it (0 or +234, then 7, 8 or 9 and nine more).
 const phone=$('phone'),mob=/^(0|\+?234)([789]\d{9})$/;
 phone?.addEventListener('blur',()=>{const v=phone.value.replace(/[\s-]/g,'');note(phone,v&&!mob.test(v)?'That isn’t a Nigerian mobile number. It looks like 0803 123 4567.':'')});
 // Email: shape, and the slips people make most with the big providers.
 const email=$('email'),slips={'gmial.com':'gmail.com','gmal.com':'gmail.com','gmai.com':'gmail.com','gmail.co':'gmail.com','gamil.com':'gmail.com','gnail.com':'gmail.com','gmail.con':'gmail.com','yaho.com':'yahoo.com','yahoo.co':'yahoo.com','yahooo.com':'yahoo.com','hotmal.com':'hotmail.com','hotmail.co':'hotmail.com','outlok.com':'outlook.com'};
 email?.addEventListener('blur',()=>{
  const v=email.value.trim().toLowerCase(),[u,d]=v.split('@');
  if(!v)return note(email);
  if(!d||!u||!d.includes('.'))return note(email,'That email isn’t complete. It looks like you@example.com.');
  note(email,slips[d]?'Did you mean '+u+'@'+slips[d]+'?':'',slips[d]&&u+'@'+slips[d]);
 });
 // Towns of the chosen state, from the same suggestions as the search box.
 const town=$('town'),state=$('state');
 if(town&&state){
  const list=document.createElement('datalist');list.id='jx-towns';town.after(list);town.setAttribute('list','jx-towns');
  let t,last='';
  town.addEventListener('input',()=>{clearTimeout(t);const q=town.value.trim();if(q.length<2||q===last)return;t=setTimeout(async()=>{
   last=q;try{const r=await fetch('/api/suggest?q='+encodeURIComponent(q));if(!r.ok)return;
    const want=state.selectedOptions[0]?.text||'',seen=new Set();list.replaceChildren();
    for(const s of await r.json()){if(s.kind!=='town'||want&&state.value&&!s.where.includes(want)||seen.has(s.name))continue;seen.add(s.name);const o=document.createElement('option');o.value=s.name;list.append(o)}
   }catch{}},180)});
 }
 // Kept in this tab only, and dropped once the code is asked for.
 const kept=['name','phone','email','role','state','town','details'];
 const save=()=>{try{sessionStorage.setItem(key,JSON.stringify(Object.fromEntries(kept.map(n=>[n,$(n)?.value||'']))))}catch{}};
 try{const d=JSON.parse(sessionStorage.getItem(key)||'{}');for(const n of kept){const b=$(n);if(b&&d[n]&&!b.value)b.value=d[n]}}catch{}
 f.addEventListener('input',save);f.addEventListener('change',save);
 // Sending.
 f.addEventListener('submit',e=>{
  if(btn.disabled){e.preventDefault();return}
  if(phone&&!mob.test(phone.value.replace(/[\s-]/g,''))){e.preventDefault();phone.dispatchEvent(new Event('blur'));phone.focus();return}
  try{sessionStorage.removeItem(key)}catch{}
  btn.disabled=true;btn.dataset.was=btn.textContent;btn.textContent='Sending your code…';
 });
 addEventListener('pageshow',()=>{if(btn.dataset.was){btn.disabled=false;btn.textContent=btn.dataset.was}});
})();
