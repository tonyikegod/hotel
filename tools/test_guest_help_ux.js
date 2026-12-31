// Run with Node.js: node --test tools/test_guest_help_ux.js
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { runInNewContext } = require('node:vm');
const assert = require('node:assert/strict');
const { test } = require('node:test');

const source = readFileSync(join(__dirname, '../internal/staffapi/web/guesthelp.js'), 'utf8');
const clean = x => JSON.parse(JSON.stringify(x));
const defer = () => { let resolve, reject; const promise = new Promise((ok, no) => { resolve = ok; reject = no; }); return { promise, resolve, reject }; };
function conversation(id, rev=1, status='waiting_hotel') {
  return { request: { id, rev, status, code: 'HR-' + id }, log: [{ id: 5, words: 'Please help' }], earlier: true };
}
function page() {
  let once = 0;
  const p = runInNewContext(source + '\nguestHelpPage()', {
    document: { getElementById: () => null }, requestID: () => 'unique-action-' + ++once,
  });
  Object.assign(p, {
    token: 'session-one', me: { id: 1 }, busy: false,
    toast() {}, refreshStatus() {}, $nextTick(fn) { fn(); },
    confirmAsk: async () => false,
  });
  p.send = async (method, path) => path.startsWith('/help?') ? { items: [], total: 0, page: 1, size: 20 } : conversation(Number(path.split('/').pop()));
  return p;
}
function select(p, id=1) { p.ghSelected = id; p.ghOne = conversation(id); }
test('only the newest inbox filter response can update the queue', async () => {
  const p = page(), old = defer(), next = defer();
  p.send = (method, path) => path.includes('show=open') ? old.promise : next.promise;
  const first = p.loadGuestHelp();
  const second = p.ghPick('done');
  next.resolve({ items: [{ id: 'closed' }], total: 1 }); await second;
  old.resolve({ items: [{ id: 'open' }], total: 1 }); await first;
  assert.equal(p.ghShow, 'done'); assert.equal(p.gh.items[0].id, 'closed');
});
test('a failed filtered inbox never presents the prior queue as matching', async () => {
  const p = page(); await p.loadGuestHelp();
  p.send = async () => { throw Object.assign(Error('offline'), { network: true }); };
  await p.ghPick('done');
  assert.equal(p.ghState, 'offline'); assert.equal(p.ghShow, 'done'); assert.equal(p.ghError, 'offline');
});
test('late detail response cannot replace the selected guest', async () => {
  const p = page(), old = defer(), next = defer();
  p.send = (method, path) => path.endsWith('/1') ? old.promise : next.promise;
  const first = p.ghOpen(1); await Promise.resolve();
  const second = p.ghOpen(2); await Promise.resolve();
  next.resolve(conversation(2)); await second;
  old.resolve(conversation(1)); await first;
  assert.equal(p.ghSelected, 2); assert.equal(p.ghOne.request.id, 2);
});
test('opening another guest or changing audience asks before discarding text', async () => {
  const p = page(); select(p); p.ghText = 'private detail';
  await p.ghOpen(2); await p.ghChangeMode('note'); await p.ghClose();
  assert.equal(p.ghSelected, 1); assert.equal(p.ghMode, 'reply'); assert.equal(p.ghText, 'private detail');
  p.confirmAsk = async () => true;
  await p.ghChangeMode('note');
  assert.equal(p.ghMode, 'note'); assert.equal(p.ghText, '');
  p.ghText = 'staff-only';
  await p.ghOpen(2);
  assert.equal(p.ghSelected, 2); assert.equal(p.ghText, ''); assert.equal(p.ghMode, 'reply');
});
test('private note mode cannot send a public reply or resolve with note text', async () => {
  const p = page(); select(p); p.ghMode = 'note'; p.ghText = 'staff only';
  const writes = []; p.api = async (m, path, b) => { writes.push(clean(b)); return conversation(1,2); };
  await p.ghSend('wrote'); await p.ghSend('resolved');
  assert.equal(writes.length, 0);
  await p.ghSend('note');
  assert.equal(writes[0].do, 'note'); assert.equal(writes[0].words, 'staff only'); assert.equal(p.ghText, '');
});
test('uncertain send retries precisely the original action, revision, words and key', async () => {
  const p = page(); select(p); p.ghText = 'Your room is ready'; const writes=[];
  p.api = async (method, path, body) => {
    writes.push({path,body:clean(body)});
    if (writes.length===1) throw Object.assign(Error('connection lost'), { network:true });
    return conversation(1,2);
  };
  await p.ghSend('wrote');
  assert.equal(p.ghPending.uncertain, true); assert.equal(p.ghText, 'Your room is ready');
  await p.ghOpen(2); await p.ghPick('done'); await p.ghChangeMode('note'); await p.ghSend('resolved');
  assert.equal(p.ghOne.request.id, 1); assert.equal(writes.length, 1);
  await p.ghSubmitPending();
  assert.deepEqual(writes[0],writes[1]); assert.equal(p.ghPending,null); assert.equal(p.ghText,'');
  assert.match(p.ghNotice,/Action confirmed/);
});
test('conflict refreshes the latest revision but preserves unsent text', async () => {
  const p = page(); select(p); p.ghText='draft';
  p.api = async () => { throw Object.assign(Error('someone answered while you had this open'), {status:409,code:'conflict'}); };
  p.send = async () => conversation(1,8);
  await p.ghSend('wrote');
  assert.equal(p.ghPending,null); assert.equal(p.ghText,'draft'); assert.equal(p.ghOne.request.rev,8);
  assert.match(p.ghNotice,/conversation changed/); assert.equal(p.ghCanWrite(),true);
});
test('non-message action preserves the draft and does not transmit its text', async () => {
  const p = page(); select(p); p.ghText='draft';
  let body; p.api = async (m,path,b) => {body=clean(b); return conversation(1,2); };
  await p.ghSend('looking'); assert.equal(body.words,''); assert.equal(p.ghText,'draft');
});
test('failed conversation refresh preserves draft yet prevents stale writes', async () => {
  const p = page(); select(p); p.ghText='draft';
  p.send = async () => {throw Error('offline');};
  await p.ghFetchDetail(1);
  assert.equal(p.ghText,'draft'); assert.equal(p.ghCanWrite(),false);
  p.api = () => {throw Error('must not write');}; await p.ghSend('wrote');
});
test('logout invalidates old reads and writes and clears sensitive state', async () => {
  const p = page(), read=defer(), write=defer(); select(p); p.ghText='guest details';
  p.send = () => read.promise; p.api = () => write.promise;
  const oldRead=p.loadGuestHelp(); const oldWrite=p.ghSend('wrote');
  p.ghReset(); p.token='session-two';
  read.resolve({ items: [{ confidential: true }] }); write.resolve(conversation(1,2));
  await Promise.all([oldRead,oldWrite]);
  assert.equal(p.ghOne,null); assert.equal(p.gh,null); assert.equal(p.ghText,''); assert.equal(p.ghPending,null);
});
test('closed requests allow only private notes', async () => {
  const p=page(); p.ghSelected=1; p.ghOne=conversation(1,4,'closed'); p.ghText='draft';
  let writes=0;p.api=async()=>{writes++;return conversation(1,5,'closed')};
  await p.ghSend('wrote'); await p.ghSend('urgent'); assert.equal(writes,0);
  p.ghMode='note';await p.ghSend('note');assert.equal(writes,1);
});
test('older history is loaded once, de-duplicated and leaves the current message intact', async () => {
  const p=page();select(p);p.ghText='draft';let reads=0;
  p.send=async()=>{reads++;return {log:[{id:1},{id:5}],earlier:false}};
  await p.ghEarlier();await p.ghEarlier();
  assert.equal(reads,1);assert.deepEqual(clean(p.ghOne.log.map(x=>x.id)),[1,5]);assert.equal(p.ghText,'draft');
});
