import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
import { test } from 'node:test';
import { setImmediate } from 'node:timers/promises';

const lib = new URL('../src/lib/', import.meta.url).href;
registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.startsWith(lib) && /^\.\/\w+$/.test(specifier)) {
      return next(`${specifier}.ts`, context);
    }
    return next(specifier, context);
  },
});

test('one setting gates both notifications, with a different faded excerpt per play', async t => {
  const starts = [], ramps = [], requests = [];
  const buffer = { duration: 7.2 };
  const window = new EventTarget();
  class AudioContext {
    currentTime = 10;
    state = 'running';
    destination = {};
    decodeAudioData = async () => buffer;
    createBufferSource() {
      return {
        start(at, offset, duration) { starts.push({ at, offset, duration, buffer: this.buffer }); },
        connect(node) { return node; },
      };
    }
    createGain() {
      const curve = [];
      ramps.push(curve);
      return {
        connect() {},
        gain: {
          setValueAtTime(value, time) { curve.push([value, time]); },
          linearRampToValueAtTime(value, time) { curve.push([value, time]); },
        },
      };
    }
  }
  window.AudioContext = AudioContext;
  const globals = {
    window, AudioContext,
    document: { documentElement: { toggleAttribute() {}, dataset: {}, style: { setProperty() {} } } },
    localStorage: {
      getItem: () => JSON.stringify({ completionSound: false, backgroundSound: true }),
      setItem() {},
    },
    fetch: async url => {
      requests.push(url);
      return new Response(new Uint8Array([0]));
    },
  };
  for (const [key, value] of Object.entries(globals)) {
    const descriptor = Object.getOwnPropertyDescriptor(globalThis, key);
    Object.defineProperty(globalThis, key, { configurable: true, writable: true, value });
    t.after(() => descriptor ? Object.defineProperty(globalThis, key, descriptor) : delete globalThis[key]);
  }
  const { getSettings, setSetting } = await import('../src/lib/settings.ts');
  const { notifyBackground, notifyRunComplete } = await import('../src/lib/notify.ts');

  assert.equal('backgroundSound' in getSettings(), false);
  notifyBackground('Background work finished');
  notifyRunComplete(null);
  await setImmediate();
  assert.deepEqual(requests, []);
  assert.deepEqual(starts, []);

  setSetting('completionSound', true);
  const values = [0.25, 0.75];
  t.mock.method(Math, 'random', () => values.shift());
  notifyBackground('Background work finished');
  notifyRunComplete(null);
  await setImmediate();

  assert.deepEqual(requests, ['/sounds/zubr.mp3']);
  assert.deepEqual(starts, [
    { at: 10, offset: 1.5, duration: 1.2, buffer },
    { at: 10, offset: 4.5, duration: 1.2, buffer },
  ]);
  for (const [[initial, start], [peak, fadeInEnd], [hold, fadeOutStart], [final, end]] of ramps) {
    assert.equal(initial, 0);
    assert.equal(start, 10);
    assert.ok(peak > 0);
    assert.equal(hold, peak);
    assert.ok(start < fadeInEnd && fadeInEnd < fadeOutStart && fadeOutStart < end);
    assert.equal(final, 0);
    assert.equal(end, 11.2);
  }
  assert.equal(ramps.length, 2);
});
