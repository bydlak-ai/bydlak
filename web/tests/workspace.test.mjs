import assert from 'node:assert/strict';
import { test } from 'node:test';
import { loadWorkspace, saveWorkspace } from '../src/lib/workspace.ts';

const headers = { 'X-Workspace-Key': 'checkout-a' };
const layout = {
  root: { kind: 'split', id: 8, dir: 'right', ratio: 0.4, a: { kind: 'pane', id: 1 }, b: { kind: 'pane', id: 3 } },
  tabs: [{ key: 5, pane: 1, sessionId: 'session', busy: true }, { key: 6, pane: 3, kind: 'history' }],
  paneActive: { 1: 5, 3: 6 }, focusedPane: 3, focusTick: 2,
};

test('cold start waits for checkout identity and snapshot together, without writing', async t => {
  let respond;
  const fetch = t.mock.method(globalThis, 'fetch', () => new Promise(resolve => { respond = resolve; }));
  const pending = loadWorkspace();
  assert.deepEqual(fetch.mock.calls.map(c => c.arguments), [['/api/workspace', { cache: 'no-store' }]]);
  respond(Response.json({ version: 1, layout }, { headers }));
  const { key, restored } = await pending;
  assert.equal(key, 'checkout-a');
  assert.equal(restored.nextKey, 7);
  assert.equal(restored.nextId, 9);
  assert.equal(restored.layout.tabs[0].resumeId, 'session');
  assert.equal(restored.layout.tabs[0].busy, false);
  assert.deepEqual(restored.layout.root, layout.root);
  assert.deepEqual(restored.layout.paneActive, layout.paneActive);
  assert.equal(restored.layout.focusedPane, 3);
  assert.equal(fetch.mock.callCount(), 1);
});

test('restoring an activity tab uses the Project title without changing its host kind or a pinned title', async t => {
  const activity = { key: 6, pane: 3, kind: 'activity', title: 'Agent activity', busy: true };
  let tab = activity;
  t.mock.method(globalThis, 'fetch', async () => Response.json({
    version: 1, layout: { ...layout, tabs: [layout.tabs[0], tab] },
  }, { headers }));

  const { restored } = await loadWorkspace();
  assert.deepEqual(restored.layout.tabs[1], { ...activity, title: 'Project', busy: false, resumeId: undefined });
  assert.equal(restored.layout.paneActive[3], 6);

  tab = { ...activity, title: 'My project', titlePinned: true };
  const pinned = await loadWorkspace();
  assert.equal(pinned.restored.layout.tabs[1].title, 'My project');
});

test('only an identified empty checkout starts clean', async t => {
  let response = new Response(null, { status: 204, headers });
  t.mock.method(globalThis, 'fetch', async () => response);
  assert.deepEqual(await loadWorkspace(), { key: 'checkout-a', restored: null });
  for (response of [new Response(null, { status: 204 }), new Response(null, { status: 500, headers }), Response.json({}, { headers })]) {
    await assert.rejects(loadWorkspace());
  }
});

test('writes carry the identity from restore, not one looked up on the reused port', async t => {
  t.mock.method(globalThis, 'fetch', async (url, opts) => {
    assert.equal(url, '/api/workspace');
    assert.equal(opts.method, 'PUT');
    assert.equal(opts.headers['X-Workspace-Key'], 'checkout-a');
    assert.deepEqual(JSON.parse(opts.body), { version: 1, layout });
    return new Response(null, { status: 409 });
  });
  await assert.rejects(saveWorkspace('checkout-a', layout), /Workspace changed/);
});
