// Node only. Exercise the dashboard's production state, with no hotel or network.
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '../../internal/cloud/owner_web/owner.js'), 'utf8');
function dashboard() {
  const scope = {localStorage: {getItem() {}, removeItem() {}}};
  for (const helper of ['pagerPage','ownerPage','ownerAlerts','ownerReports','ownerTransfers','ownerJobs','ownerBilling']) {
    scope[helper] = () => ({});
  }
  const app = vm.runInNewContext(source + '\nowner()', scope);
  app.unpaid = () => false;
  app.month = '2026-12';
  app.pageSize = () => 25;
  return app;
}
function figures(month) {
  return {month, today_figures: {received_kobo: 0, earned_kobo: 2500000},
    period: {occupancy_pct: 0}, before: {}, owing: {kobo: 0}};
}
const reply = overview => async (_, route) => route === '/today'
  ? {in_house: 0, arrivals: [], departures: []}
  : route.startsWith('/report?') ? {occupancy_pct: 0} : overview;
test('distinguish a valid zero from missing figures, keep the last valid month only', async () => {
  const app = dashboard();
  app.api = reply(figures(app.month));
  await app.show('overview');
  assert.equal(app.tabErr, '');
  assert.equal(app.naira(app.ov.today_figures.received_kobo), '₦0');
  assert.equal(app.naira(undefined), 'Unavailable');
  app.api = reply({});
  await app.show('overview');
  assert.match(app.tabErr, /last update/);
  assert.equal(app.ov.month, '2026-12');
  app.month = '2026-11';
  await app.show('overview');
  assert.equal(app.ov, null);
  assert.equal(app.tabAt.overview, undefined);
  assert.equal(app.loadingView, false);
});
test('out-of-order replies and logout cannot restore old figures', async () => {
  const app = dashboard();
  let done;
  app.api = reply(new Promise(resolve => { done = resolve; }));
  const old = app.show('overview');
  app.month = '2026-11';
  app.api = reply(figures(app.month));
  await app.show('overview');
  done(figures('2026-12'));
  await old;
  assert.equal(app.ov.month, '2026-11');
  app.api = reply(new Promise(resolve => { done = resolve; }));
  const stale = app.show('overview');
  app.logout();
  done(figures('2026-11'));
  await stale;
  assert.equal(app.ov, null);
  assert.equal(app.tabAt.overview, undefined);
});
test('no empty state after a failed read, or mixed booking and cancellation pages', async () => {
  const app = dashboard();
  app.api = async () => {throw new Error('unavailable');};
  await app.show('payments');
  assert.equal(app.tabAt.payments, undefined);
  assert.match(app.tabErr, /unavailable/);
  app.api = async () => [];
  await app.show('payments');
  assert.ok(app.tabAt.payments);
  app.api = async (_, route) => {
    if (route === '/cancel-requests') throw new Error('unavailable');
    return {items: [{ref: 'example'}]};
  };
  await app.show('bookings');
  assert.equal(app.tabAt.bookings, undefined);
  assert.equal(app.bookings.length, 0);
  app.api = async () => null;
  await app.show('shifts');
  assert.ok(app.tabAt.shifts);
});
