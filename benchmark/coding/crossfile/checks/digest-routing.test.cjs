const assert = require('node:assert/strict');
const { test } = require('node:test');
const { canonicalTopic } = require('./build/topics.js');
const { recipients } = require('./build/digest.js');

test('canonical topics trim, lowercase and resolve the incident alias', () => {
  assert.equal(canonicalTopic('  INCIDENTS '), 'incident');
  assert.equal(canonicalTopic('Billing\t'), 'billing');
  assert.equal(canonicalTopic('incidents-old'), 'incidents-old');
});

test('filters paused rows and deduplicates matching IDs in input order', () => {
  const rows = [
    { id: 'a', topics: ['billing'] },
    { id: 'b', topics: ['incident'], paused: true },
    { id: 'c', topics: [' INCIDENTS '] },
    { id: 'a', topics: ['Incident', 'incident'] },
    { id: 'c', topics: ['incident'] },
    { id: 'b', topics: ['incidents'], paused: false },
    { id: 'blank', topics: ['  '] },
  ];
  assert.deepEqual(recipients(rows, ' INCIDENT '), ['c', 'a', 'b']);
  assert.deepEqual(recipients(rows, ' BILLING '), ['a']);
  assert.deepEqual(recipients(rows, '\t'), []);
  assert.deepEqual(recipients(rows, 'shipping'), []);
});
