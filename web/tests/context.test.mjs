import assert from 'node:assert/strict';
import { test } from 'node:test';
import { contextLabel } from '../src/lib/contextLabel.ts';

test('capacity provenance and last-response usage are independent', () => {
  const label = contextLabel('local', {id:'local', endpoint:'https://example.test', context_length:128, context_source:'configured'});
  assert.match(label, /example.test · Model: local · Context limit: 128 tokens \(configured\) · Latest response usage: unknown/);
  assert.match(contextLabel('local', undefined, 23), /Context limit: unknown · Latest response usage: 23 tokens/);
});
