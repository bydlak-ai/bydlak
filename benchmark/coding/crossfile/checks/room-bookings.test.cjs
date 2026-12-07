const assert = require('node:assert/strict');
const { test } = require('node:test');
const { overlaps } = require('./build/interval.js');
const { canBook } = require('./build/calendar.js');
const booking = (room, start, end, status = 'active') => ({ room, start, end, status });

test('intervals are half-open and empty intervals never overlap', () => {
  assert.equal(overlaps(10, 20, 20, 30), false);
  assert.equal(overlaps(10, 20, 15, 15), false);
  assert.equal(overlaps(15, 15, 10, 20), false);
  assert.equal(overlaps(10, 20, 9, 11), true);
  assert.equal(overlaps(10, 20, 11, 12), true);
});

test('only active bookings for the requested room can block a slot', () => {
  const existing = [booking('A', 10, 20), booking('B', 19, 40), booking('A', 20, 30, 'cancelled')];
  assert.equal(canBook(existing, 'A', 20, 30), true);
  assert.equal(canBook(existing, 'A', 19, 21), false);
  assert.equal(canBook(existing, 'B', 20, 30), false);
  assert.equal(canBook(existing, 'C', 20, 30), true);
  assert.equal(canBook([], 'A', 0, 0), false);
  assert.equal(canBook([], 'A', 10, 0), false);
});
