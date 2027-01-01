// Run: node --test tools/test_staff_notification_ux.js
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { runInNewContext } = require('node:vm');
const assert = require('node:assert/strict');
const { test } = require('node:test');
const source=readFileSync(join(__dirname,'../internal/staffapi/web/notifications.js'),'utf8');
const defer=()=>{let resolve,reject;const promise=new Promise((ok,no)=>{resolve=ok;reject=no});return {resolve,reject,promise}};
function page(){
  const doc={title:'',hidden:false,on:{},addEventListener(k,f){(this.on[k]=this.on[k]||[]).push(f)}}, loc={hash:''};
  const p=runInNewContext(source+'\nnotificationsPage()', {document:doc,location:loc,clearInterval(){},setInterval(f){doc.tick=f;return 1}});
  Object.assign(p,{me:{id:1},token:'session-a',bellSession:'session-a',hotel:'Test Hotel',doc,loc,toast(){}});
  return p;
}
test('slow notification poll is coalesced rather than duplicated',async()=>{
  const p=page(), d=defer();let calls=0;
  p.api=()=>{calls++;return d.promise};
  const first=p.loadBell();await p.loadBell();await p.loadBell();
  assert.equal(calls,1);d.resolve({unread:3,items:[]});await first;
  assert.equal(p.bell.unread,3);assert.equal(p.bellLoading,false);
});
test('notification read mutation cannot be overwritten by an earlier poll',async()=>{
  const p=page(),d=defer();
  p.api=(method)=>method==='GET'?d.promise:Promise.resolve({unread:0,items:[]});
  const old=p.loadBell();await p.bellReadAll();d.resolve({unread:4,items:[]});await old;
  assert.equal(p.bell.unread,0);assert.equal(p.doc.title,'Test Hotel · HMS');
});
test('notification navigation is immediate even on a slow connection',async()=>{
  const p=page(),d=defer();p.api=()=>d.promise;p.bell.open=true;
  const write=p.bellGo({id:1,read:false,link:'#/rooms'});
  assert.equal(p.loc.hash,'#/rooms');assert.equal(p.bell.open,false);assert.equal(p.bellMutating,true);
  d.resolve({unread:0,items:[]});await write;assert.equal(p.bellMutating,false);
});
test('a failed refresh preserves the previously confirmed list and exposes error',async()=>{
  const p=page();p.bellShow({unread:2,items:[{id:1}]});
  p.api=async()=>{throw Error('offline')};await p.loadBell();
  assert.equal(p.bell.unread,2);assert.equal(p.bell.items[0].id,1);assert.match(p.bellError,/last known/);
  p.api=async()=>({unread:0,items:[]});await p.loadBell();assert.equal(p.bellError,'');
});
test('notification mutations are serialized and failures do not invent successful state',async()=>{
  const p=page(),d=defer();let calls=0;p.bellShow({unread:1,items:[{id:1}]});
  p.api=()=>{calls++;return d.promise};const first=p.bellRemove({id:1});
  await p.bellReadAll();assert.equal(calls,1);d.reject(Error('lost response'));await first;
  assert.equal(p.bell.unread,1);assert.match(p.bellError,/could not be confirmed/);assert.equal(p.bellMutating,false);
});
test('a new session starts with a clean bell and rejects late data from the old staff account',async()=>{
  const p=page(),old=defer(),next=defer();p.api=()=>old.promise;const request=p.loadBell();
  p.token='session-b';p.api=()=>next.promise;p.startBell();
  assert.equal(p.bell.items.length,0);old.resolve({unread:7,items:[{id:123}]});await request;
  assert.equal(p.bell.items.length,0);assert.equal(p.bellLoading,true);
  next.resolve({unread:1,items:[{id:999}]});await Promise.resolve();await Promise.resolve();
  assert.equal(p.bell.items[0].id,999);assert.equal(p.bell.unread,1);
});
test('a hidden tab asks nothing, and asks at once when somebody comes back (T241)',async()=>{
  const p=page();let calls=0;p.api=async()=>{calls++;return {unread:0,items:[]}};
  p.startBell();p.startBell();await Promise.resolve();await Promise.resolve();await Promise.resolve();
  const was=calls;p.doc.hidden=true;p.doc.tick();await Promise.resolve();assert.equal(calls,was);
  assert.equal(p.doc.on.visibilitychange.length,1);
  p.doc.hidden=false;p.doc.on.visibilitychange[0]();await Promise.resolve();assert.equal(calls,was+1);
});
test('"mark all" covers only what was on the screen (T241)',async()=>{
  const p=page();let sent;p.bellShow({unread:2,items:[{id:9},{id:4}]});
  p.api=async(m,u,b)=>{sent=b;return {unread:0,items:[]}};await p.bellReadAll();assert.equal(sent.up_to,9);
});
