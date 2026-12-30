const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '../../internal/staffapi/web/accounts.js'), 'utf8');
const check = vm.runInNewContext(source + '\ncheckBankCSV', { TextDecoder, performance });
const ledger = { from: '2026-01-01', to: '2026-03-01', opening_kobo: 0, closing_kobo: 200 };
const header = 'Date,Reference,Amount\n';
const run = (text, end = '2', cancelled = () => false, book = ledger) =>
  check(new Blob([text]), book, '0', end, () => {}, cancelled);

test('02, 04: exact duplicates retained, different references distinct, BOM and CRLF', async () => {
  const r = await run('\uFEFF' + header + '2026-01-01,A,1\r\n2026-01-01,A,1\r\n2026-01-01,B,1\r\n2026-02-28,,-1');
  assert.equal(r.count, 4);
  assert.equal(r.repeats, 1);
  assert.equal(r.agrees, true);
  assert.equal(r.incoming, '₦3.00');
  assert.equal(r.outgoing, '₦1.00');
});

test('08: debit and credit columns, statement and ledger differences', async () => {
  const text = 'Date,Reference,Debit,Credit\n2026-02-01,A,,2.11\n2026-02-02,B,0.10,';
  const r = await run(text, '2.01');
  assert.equal(r.after, '₦0.01');
  assert.equal(r.agrees, false);
  await assert.rejects(run(text), /ends at/);
  await assert.rejects(run(text + '1'), /positive debit/);
});

test('05, 06, 09, 10: fail closed without echoing sensitive rows', async () => {
  for (const row of ['2026-02-29,A,2', '2026-03-01,A,2', '01/02/2026,A,2', '2026-02-01,=PRIVATE,2',
    '2026-02-01,A,2.001', '2026-02-01,A,1e5', '2026-02-01,A,92233720368547758.08', 'x'.repeat(40000)]) {
    await assert.rejects(run(header + row), e => /Row 2/.test(e.message) && !e.message.includes('PRIVATE'));
  }
  await assert.rejects(run(header + '2026-01-01,A,2', '2', () => true), /stopped/);
  await assert.rejects(run(new Uint8Array([255])), /UTF-8/);
  await assert.rejects(run('USD,Reference,Amount'), /column/);
  await assert.rejects(run(new Uint8Array(12 * 1024 * 1024 + 1)), /12 MB/);
  await assert.rejects(run(header, '2', undefined, { ...ledger, opening_kobo: 2 ** 53 }), /precision/);
});

test('63: chunk boundaries and row limit', async () => {
  const rows = '2026-01-01,,0.01\n'.repeat(100000);
  const r = await run(header + rows, '1000');
  assert.equal(r.count, 100000);
  assert.equal(r.repeats, 99999);
  await assert.rejects(run(header + rows + '2026-01-01,,1'), /100,000/);
});
