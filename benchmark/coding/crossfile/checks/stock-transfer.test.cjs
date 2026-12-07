const assert = require('node:assert/strict');
const { test } = require('node:test');
const { available } = require('./build/stock.js');
const { planTransfer } = require('./build/transfer.js');

test('available stock subtracts reservations without going below zero', () => {
  assert.equal(available({ onHand: 12, reserved: 3 }), 9);
  assert.equal(available({ onHand: 4, reserved: 6 }), 0);
});

test('transfers honor shelf priority, skip the destination, and allow partial fulfillment', () => {
  const bins = [
    { id: 'dest', onHand: 99, reserved: 0 },
    { id: 'x', onHand: 10, reserved: 8 },
    { id: 'y', onHand: 2, reserved: 3 },
    { id: 'z', onHand: 5, reserved: 1 },
  ];
  assert.deepEqual(planTransfer(bins, 'dest', 5), [{ from: 'x', quantity: 2 }, { from: 'z', quantity: 3 }]);
  assert.deepEqual(planTransfer(bins, 'dest', 20), [{ from: 'x', quantity: 2 }, { from: 'z', quantity: 4 }]);
  assert.deepEqual(planTransfer(bins, 'dest', 1), [{ from: 'x', quantity: 1 }]);
  assert.deepEqual(planTransfer(bins, 'dest', 0), []);
  assert.deepEqual(planTransfer([], 'dest', 2), []);
});
