import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fetchCheckEvidence } from '../src/lib/checkEvidence.ts';

test('current worktree evidence is read without caching, preserving stale status and reason', async (t) => {
  const signal = new AbortController().signal;
  const responses = [
    { status: 'passed', tree: 'before', command: ['go', 'test', './...'] },
    { status: 'not checked', tree: 'after', reason: 'tree changed since check' },
  ];
  const fetch = t.mock.method(globalThis, 'fetch', async (url, opts) => {
    assert.equal(url, '/api/evidence');
    assert.deepEqual(opts, { cache: 'no-store', signal });
    return Response.json(responses.shift());
  });
  assert.deepEqual(await fetchCheckEvidence(signal), {
    status: 'passed', tree: 'before', command: ['go', 'test', './...'],
  });
  assert.deepEqual(await fetchCheckEvidence(signal), {
    status: 'not checked', tree: 'after', reason: 'tree changed since check',
  });
  assert.equal(fetch.mock.callCount(), 2);
});

test('transport failure is not returned as a check result', async (t) => {
  t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 503 }));
  await assert.rejects(fetchCheckEvidence(new AbortController().signal), /evidence: 503/);
});
