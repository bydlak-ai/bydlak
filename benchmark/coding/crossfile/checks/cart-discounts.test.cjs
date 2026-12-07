const assert = require('node:assert/strict');
const { test } = require('node:test');
const { discountFor } = require('./build/voucher.js');
const { totalCents } = require('./build/cart.js');

test('discounts only sale lines, including quantity, and floors once', () => {
  const lines = [
    { kind: 'sale', unitCents: 19, quantity: 2 },
    { kind: 'sale', unitCents: 9, quantity: 3 },
    { kind: 'gift', unitCents: 200, quantity: 1 },
  ];
  assert.equal(totalCents(lines, 'SAVE10'), 259);
  assert.equal(totalCents(lines, 'UNKNOWN'), 265);
  assert.equal(totalCents([lines[2]], 'SAVE10'), 200);
  assert.equal(totalCents([], 'SAVE10'), 0);
});

test('voucher codes ignore case and surrounding whitespace', () => {
  assert.equal(discountFor('  save10\t', 65), 6);
  assert.equal(discountFor('SAVE 10', 100), 0);
  assert.equal(totalCents([{ kind: 'sale', unitCents: 80, quantity: 2 }], ' save10 '), 144);
});
