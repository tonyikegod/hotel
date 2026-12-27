// The complete FAQ is rendered on the server; this only filters it locally.
(() => {
 const panel=document.getElementById('faq-lookup'), input=document.getElementById('faq-search'), list=document.getElementById('faq-list');
 if(!panel||!input||!list)return;
 const groups=[...list.querySelectorAll('[data-faq-group]')].map(group=>({group,items:[...group.querySelectorAll('[data-faq-item]')].map(item=>({item,text:item.textContent.toLowerCase()}))}));
 const count=document.getElementById('faq-count'), empty=document.getElementById('faq-empty');
 const filter=()=>{
  const words=input.value.toLowerCase().trim().split(/\s+/).filter(Boolean);
  let visible=0;
  for(const {group,items} of groups){
   let found=0;
   for(const {item,text} of items){
    const show=words.every(word=>text.includes(word));item.hidden=!show;if(show)found++;
   }
   group.hidden=found===0;visible+=found;
  }
  count.textContent=visible+' question'+(visible===1?'':'s')+' found';
  empty.hidden=visible!==0;
 };
 input.addEventListener('input',filter);
 document.getElementById('faq-reset').addEventListener('click',()=>{input.value='';filter();input.focus()});
 document.querySelectorAll('.support-nav a').forEach(link=>link.addEventListener('click',()=>{if(input.value){input.value='';filter()}}));
 panel.hidden=false;filter();
})();
