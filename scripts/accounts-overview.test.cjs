// Run from the repository root with node --test scripts/accounts-overview.test.cjs.
const assert = require('node:assert/strict');
const { test } = require('node:test');
const fs = require('node:fs');
const vm = require('node:vm');

function page() {
  const context = vm.createContext({ fmtDate: d => d });
  vm.runInContext(fs.readFileSync('internal/staffapi/web/accounts.js', 'utf8'), context);
  return Object.assign(context.accountsPage(), {
    acNames: [], today: '2026-12-30', rp: { month: '2026-12' },
    period() { return { from: this.rp.month + '-01', to: this.today }; },
    run: fn => fn(),
    api: async (_, url) => ({ ...Object.fromEntries(new URLSearchParams(url.split('?')[1])), upto: '2026-12-29', trial: [], url }),
  });
}

test('a late summary cannot replace a newer period', async () => {
  const a = page(), api = a.api;
  let resume, started;
  const pending = new Promise(resolve => { started = resolve; });
  a.api = (_, url) => url.includes('summary')
    ? new Promise(resolve => { resume = resolve; started(); }) : api(_, url);
  const old = a.loadAccounts();
  await pending;
  a.rp.month = '2026-11';
  a.api = api;
  await a.loadAccounts();
  resume({ url: 'old' });
  await old;
  assert.equal(a.acStatus, 'ready');
  assert.match(a.acBooks.url, /from=2026-11-01/);
  assert.match(a.acS.url, /from=2026-11-01/);
});

test('a missing response hides the old overview until retry', async () => {
  const a = page(), api = a.api;
  await a.loadAccounts();
  for (const endpoint of ['statements', 'summary']) {
    a.api = (_, url) => url.includes(endpoint) ? null : api(_, url);
    await a.loadAccounts();
    assert.equal(a.acStatus, 'error');
    a.api = api;
    await a.loadAccounts();
    assert.equal(a.acStatus, 'ready');
  }
});

test('keyboard readout preserves kobo and unavailable values stay unknown', () => {
  const a = page();
  assert.equal(a.acMoney(-10001), '−₦100.01');
  assert.equal(a.acMoney(1234567890123456), '₦12,345,678,901,234.56');
  for (const x of [null, undefined, NaN, 2 ** 53]) assert.equal(a.acMoney(x), 'Unavailable');
  a.acBooks = { days: [{ date: '2026-12-01', income_kobo: 321, expenses_kobo: 1 }] };
  a.acMove(1);
  assert.match(a.acRead(), /₦3.21, spent ₦0.01/);
});

test('invalid date selections never silently show the default month', async () => {
  const a = page();
  a.rp = { custom: true, month: '2026-12', from: '2026-12-10', to: '2026-12-02' };
  a.api = () => assert.fail('invalid period requested');
  await a.loadAccounts();
  assert.equal(a.acStatus, 'dates');
});

test('the summary and statement must describe the same period and cutoff', async () => {
  for (const field of ['from', 'to', 'upto']) {
    const a = page(), original = a.api;
    a.api = async (_, url) => {
      const result = await original(_, url);
      if (url.includes('/summary')) result[field] = '2025-11-01';
      return result;
    };
    await a.loadAccounts();
    assert.equal(a.acStatus, 'mismatch');
    assert.equal(a.acBooks, null);
  }
});

test('profit breakdown uses statement values, including a tax credit', () => {
  const a = page();
  a.acS = { operating: { kobo: 700 }, before_tax: { kobo: -300 }, income_tax: { kobo: -200 }, net_profit: { kobo: -100 } };
  assert.deepEqual(Array.from(a.acResults(), r => r.amount), ['₦7.00', '−₦3.00', '−₦2.00', '−₦1.00']);
  assert.equal(a.acResults()[2].name, 'Income tax credit');
  a.acS.net_profit.kobo = null;
  assert.equal(a.acResults()[3].amount, 'Unavailable');
});

test('failed ledger or daily entries do not leave a stale export on screen', async () => {
  for (const tab of ['accounts', 'journal']) {
    const a = page();
    a.actab = tab;
    if (tab === 'accounts') a.acLKey = 'transfer';
    a.farList = async () => null;
    await a.loadAccounts();
    assert.equal(a.acStatus, 'error');
    a.farList = async () => ({});
    await a.loadAccounts();
    assert.equal(a.acStatus, 'ready');
  }
});
