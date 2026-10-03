import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { runInNewContext } from 'node:vm';
import { getHostPreferences, initHostSettings, updateHostSettings } from '../src/lib/hostSettings.ts';

const bootstrap = readFileSync(new URL('../index.html', import.meta.url), 'utf8')
  .match(/<script id="motion-bootstrap">([\s\S]*?)<\/script>/)[1];
const mirrorKey = 'bydlak.motion';

function environment(mirror, reduced = false) {
  const root = {
    dataset: {},
    focus: false,
    toggleAttribute(name, on) { assert.equal(name, 'data-focus'); this.focus = on; },
  };
  const media = new EventTarget();
  media.matches = reduced;
  const context = {
    document: { documentElement: root },
    window: { matchMedia: () => media },
    localStorage: {
      getItem(key) { assert.equal(key, mirrorKey); return mirror; },
      setItem(key, value) { assert.equal(key, mirrorKey); mirror = value; },
    },
  };
  const setReduced = (matches) => {
    media.matches = matches;
    media.dispatchEvent(Object.assign(new Event('change'), { matches }));
  };
  return { root, context, setReduced, mirror: () => JSON.parse(mirror) };
}

for (const [mirror, reduced, focus, juice] of [
  [null, false, false, 'wild'],
  ['{"focus":true,"juice":"calm"}', false, true, 'off'],
  ['{"focus":false,"juice":"calm"}', false, false, 'calm'],
  ['{"juice":"off"}', false, false, 'off'],
  ['{"juice":"wild"}', true, false, 'off'],
  ['{broken', true, false, 'off'],
]) {
  test(`pre-paint motion: ${mirror}, reduced=${reduced}`, () => {
    const { root, context } = environment(mirror, reduced);
    runInNewContext(bootstrap, context);
    assert.equal(root.focus, focus);
    assert.equal(root.dataset.juice, juice);
  });
}

test('host settings reconcile the mirror, apply live, and roll back failed saves', async t => {
  const { root, context, setReduced, mirror } = environment('{"focus":true,"juice":"wild"}');
  for (const [key, value] of Object.entries(context)) {
    const descriptor = Object.getOwnPropertyDescriptor(globalThis, key);
    Object.defineProperty(globalThis, key, { configurable: true, value });
    t.after(() => {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor);
      else delete globalThis[key];
    });
  }
  let host = { focus: false, juice: 'calm', subagent_model: 'helper' };
  let fail = false;
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    assert.equal(url, '/api/settings');
    if (options?.method === 'PUT') {
      if (fail) return new Response('unavailable', { status: 503 });
      host = JSON.parse(options.body);
      return new Response(null, { status: 204 });
    }
    return Response.json(host);
  });
  const initialized = initHostSettings();
  assert.equal(root.focus, true);
  assert.equal(root.dataset.juice, 'off');
  await initialized;
  assert.equal(root.focus, false);
  assert.equal(root.dataset.juice, 'calm');
  assert.deepEqual(mirror(), { focus: false, juice: 'calm' });

  const enabling = updateHostSettings({ focus: true });
  assert.equal(getHostPreferences().focus, true);
  assert.equal(root.dataset.juice, 'off');
  assert.deepEqual(mirror(), { focus: false, juice: 'calm' });
  await enabling;
  assert.deepEqual(host, { focus: true, juice: 'calm', subagent_model: 'helper' });
  assert.deepEqual(mirror(), { focus: true, juice: 'calm' });

  setReduced(true);
  await updateHostSettings({ focus: false });
  assert.equal(root.focus, false);
  assert.equal(root.dataset.juice, 'off');
  assert.deepEqual(mirror(), { focus: false, juice: 'calm' });
  setReduced(false);
  assert.equal(root.dataset.juice, 'calm');

  fail = true;
  await updateHostSettings({ focus: true });
  assert.equal(getHostPreferences().saveError, true);
  assert.equal(root.focus, false);
  assert.equal(root.dataset.juice, 'calm');
  assert.deepEqual(mirror(), { focus: false, juice: 'calm' });
});
