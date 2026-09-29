const assert = require('node:assert/strict');
const { test } = require('node:test');
const { normalizePollInput, normalizePollDurationHours } = require('./dist/polls.js');

const poll = (options, fields = {}) => ({ question: '  Lunch?  ', options, ...fields });

test('rejects trimmed, case-insensitive duplicates instead of removing them', () => {
  for (const options of [
    ['A', 'A', 'B'], ['Pizza', 'Sushi', ' pizza '], ['Öl', '\töl\t', 'Tea'],
  ]) {
    assert.throws(() => normalizePollInput(poll(options)), /duplicate/i);
  }
});

test('keeps validation order', () => {
  assert.throws(() => normalizePollInput(poll(['A', ' '])), /at least 2/);
  assert.throws(() => normalizePollInput(poll(['A', 'A', 'B']), { maxOptions: 2 }), /at most 2/);
  assert.throws(() => normalizePollInput(poll(['A', 'a', 'B'], { maxSelections: 0, durationHours: 0 })), /duplicate/i);
  assert.throws(() => normalizePollInput(poll(['A', 'B'], { maxSelections: 3 })), /option count/);
  assert.throws(() => normalizePollInput(poll(['A', 'B'], { durationHours: 0 })), /durationHours/);
});

test('keeps distinct labels, trimmed spelling, order, and input array', () => {
  const options = Object.freeze(['  Pizza ', ' ', '\t', 'SuSHi', 'a b', 'a  b', 'é', 'e\u0301']);
  assert.deepEqual(normalizePollInput(poll(options, { maxSelections: 2.8, durationHours: 4.9 }), { maxOptions: 6 }), {
    question: 'Lunch?', options: ['Pizza', 'SuSHi', 'a b', 'a  b', 'é', 'e\u0301'], maxSelections: 2, durationHours: 4,
  });
  assert.deepEqual(normalizePollInput(poll(['A', 'B'])), {
    question: 'Lunch?', options: ['A', 'B'], maxSelections: 1, durationHours: undefined,
  });
  assert.equal(normalizePollDurationHours(undefined, { defaultHours: 24, maxHours: 48 }), 24);
  assert.equal(normalizePollDurationHours(999, { defaultHours: 24, maxHours: 48 }), 48);
  assert.equal(normalizePollDurationHours(0, { defaultHours: 24, maxHours: 48 }), 1);
});
