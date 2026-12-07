import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fetchSkills } from '../src/lib/skills.ts';

test('loads global and local skill metadata from the workspace host', async t => {
  const skills = [
    { name: 'review', description: 'Review changes', scope: 'global' },
    { name: 'deploy', description: 'Deploy this project', scope: 'local', manualOnly: true },
  ];
  const { signal } = new AbortController();
  const fetch = t.mock.method(globalThis, 'fetch', async () => Response.json({ skills }));

  assert.deepEqual(await fetchSkills(signal), skills);
  assert.deepEqual(fetch.mock.calls[0].arguments, ['/api/skills', { signal }]);
});

test('distinguishes an empty catalog from a failed response', async t => {
  let response = Response.json({ skills: [] });
  t.mock.method(globalThis, 'fetch', async () => response);
  assert.deepEqual(await fetchSkills(), []);

  response = new Response(null, { status: 503 });
  await assert.rejects(fetchSkills(), /503/);

  response = Response.json({});
  await assert.rejects(fetchSkills(), /skills/);
});
