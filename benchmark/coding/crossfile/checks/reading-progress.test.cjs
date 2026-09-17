const assert = require('node:assert/strict');
const { test } = require('node:test');
const { pagesRead } = require('./build/chapter.js');
const { progressPercent } = require('./build/book.js');

test('chapter readings are clamped to chapter bounds', () => {
  assert.equal(pagesRead({ pages: 10, read: -1 }), 0);
  assert.equal(pagesRead({ pages: 10, read: 12 }), 10);
  assert.equal(pagesRead({ pages: 0, read: 8 }), 0);
  assert.equal(pagesRead({ pages: 10, read: 4 }), 4);
});

test('book progress is weighted by pages and rounded once', () => {
  assert.equal(progressPercent([{ pages: 90, read: 30 }, { pages: 10, read: 40 }]), 40);
  assert.equal(progressPercent([{ pages: 100, read: 0 }, { pages: 0, read: 0 }]), 0);
  assert.equal(progressPercent([{ pages: 2, read: 1 }, { pages: 4, read: 0 }]), 17);
  assert.equal(progressPercent([{ pages: 2, read: 2 }, { pages: 3, read: 3 }]), 100);
  assert.equal(progressPercent([{ pages: 0, read: 20 }]), 0);
  assert.equal(progressPercent([]), 0);
});
