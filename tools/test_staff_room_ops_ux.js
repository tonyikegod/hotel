// Run with Node.js: node --test tools/test_staff_room_ops_ux.js
// No package install or browser dependencies; exercise the existing Alpine state functions.
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { runInNewContext } = require('node:vm');
const assert = require('node:assert/strict');
const { test } = require('node:test');

function page(name, factory) {
  const source = readFileSync(join(__dirname, '..', 'internal/staffapi/web', name + '.js'), 'utf8');
  return runInNewContext(source + '\n' + factory + '()', {
    URLSearchParams, label: x => String(x), document: { getElementById: () => null },
  });
}
const json = x => JSON.parse(JSON.stringify(x));
function hkPage() {
  const p = page('housekeeping', 'housekeepingPage');
  Object.assign(p, {
    today: '2026-12-31', has: () => true, busy: false, pages: {},
    pageReset(k) { this.pages[k] = 1; }, addDaysJS: () => '2027-01-01',
    toast() {}, $nextTick(fn) { fn(); },
  });
  p.hk.date = p.today; p.hkLoadedDate = p.today; p.hk.to = '8';
  p.hk.rooms = [
    { id: 1, number: '101', type_name: 'Standard', hk_status: 'dirty' },
    { id: 2, number: '102', type_name: 'Deluxe', hk_status: 'out_of_order' },
    { id: 3, number: '103', type_name: 'Standard', hk_status: 'dirty', dnd: true },
    { id: 4, number: '104', type_name: 'Standard', hk_status: 'dirty' },
    { id: 5, number: '105', type_name: 'Deluxe', hk_status: 'dirty' },
  ];
  p.hk.tasks = [
    { id: 20, room_id: 2, room_number: '102', room_status: 'out_of_order', status: 'to_clean', staff_id: 8 },
    { id: 30, room_id: 3, room_number: '103', dnd: true, status: 'to_clean' },
    { id: 40, room_id: 4, room_number: '104', status: 'cleaning' },
  ];
  return p;
}
test('housekeeping: selection obeys room filter, do-not-disturb, maintenance and started jobs', () => {
  const p = hkPage();
  p.hkRoomQuery = 'Standard'; p.hkPickDirty();
  assert.deepEqual(json(p.hkPicked()), [1]);
  p.hkRoomQuery = ''; p.hkPickDirty();
  assert.deepEqual(json(p.hkPicked()), [1, 5]);
  p.hk.sel = { 1: true, 2: true, 3: true, 4: true, 5: true, 999: true };
  assert.deepEqual(json(p.hkPicked()), [1, 5]);
  p.hk.to = '0';
  assert.equal(p.hkAssignBlock(p.hk.rooms[1]), '');
  p.hkClearPicked(); assert.deepEqual(json(p.hkPicked()), []);
});
test('housekeeping: holds do not inflate actionable task counters', async () => {
  const p = hkPage();
  assert.equal(p.hkCount('to_clean'), 0);
  p.hkFilterTasks('blocked');
  assert.deepEqual(json(p.hkTaskRows().map(t => t.id)), [20, 30]);
  p.hkQuery = '103';
  assert.deepEqual(json(p.hkTaskRows().map(t => t.id)), [30]);
  p.run = () => { throw Error('unexpected write'); };
  await p.hkStart(p.hk.tasks[0]); await p.hkPass(p.hk.tasks[1]);
});
test('housekeeping: a failed refresh is not an empty queue and cannot assign stale data', async () => {
  const p = hkPage();
  p.api = async () => { throw Error('Server offline'); };
  await p.loadHK();
  assert.equal(p.hkReady(), false);
  assert.equal(p.hkError, 'Server offline');
  assert.equal(p.hk.tasks.length, 3);
  p.run = () => { throw Error('unexpected write'); };
  await p.hkAssign();
});
test('housekeeping: changing dates discards selection and late responses', async () => {
  const p = hkPage(), pending = [];
  p.hk.sel = { 1: true };
  p.api = (method, path) => path.startsWith('/hk/tasks') ? new Promise(resolve => pending.push(resolve)) : Promise.resolve([]);
  const first = p.loadHK();
  p.hk.date = '2027-01-01';
  const second = p.hkChangeDay();
  assert.deepEqual(json(p.hk.sel), {});
  pending[1]([{ id: 200, room_id: 1 }]); await second;
  pending[0]([{ id: 100, room_id: 1 }]); await first;
  assert.equal(p.hkLoadedDate, '2027-01-01');
  assert.equal(p.hk.tasks[0].id, 200);
  assert.equal(p.hkReady(), true);
});
function mtPage() {
  const p = page('maintenance', 'maintenancePage');
  Object.assign(p, { far: {}, busy: false, has: () => true, me: { id: 1 }, $nextTick(fn) { fn(); } });
  return p;
}
test('maintenance: room filtering is server-side and a failed load has an error state', async () => {
  const p = mtPage();
  p.mtRoomFilter = '42';
  p.farList = async (key, path, set) => {
    assert.equal(key, 'faults');
    assert.equal(path, '/maintenance?show=active&room_id=42');
    set([{ id: 1 }]); p.far.faults = { total: 50 };
    return {};
  };
  await p.mtFilterRoom();
  assert.equal(p.mtListError, '');
  assert.equal(p.mtQueueTotal(), 50);
  p.farList = async () => null;
  await p.mtFilterRoom();
  assert.match(p.mtListError, /Could not load/);
});
test('maintenance: hold release requires a separate confirmation and never promises a sellable room', async () => {
  const p = mtPage(), writes = [];
  p.mtDo = (...args) => writes.push(args);
  p.mtOpen({ id: 17, room_number: '102', title: 'Leak', out_of_order: true }, 'hold');
  assert.equal(writes.length, 0);
  p.mtSubmit();
  assert.deepEqual(json(writes[0].slice(0, 3)), [17, 'out-of-order', { on: false }]);
  assert.match(writes[0][3], /check room readiness/);
});
test('maintenance: room drawer prefills the repair form and closes the drawer', () => {
  const p = mtPage();
  p.tile = { id: 12 };
  p.go = (...args) => { p.navigation = args; };
  p.mtReportRoom(12);
  assert.equal(p.mtNew.room_id, '12');
  assert.equal(p.mtNewOpen, true);
  assert.equal(p.tile, null);
  assert.deepEqual(json(p.navigation), ['maintenance', 'new']);
});
