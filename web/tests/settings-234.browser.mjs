// From the repo root: node web/tests/settings-234.browser.mjs (Node 22+, Chromium or CHROMIUM=/path/to/chrome).
import assert from 'node:assert/strict';
import { spawn, execFileSync } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { chatFixture } from './fixtures/chat-233.mjs';

const web = fileURLToPath(new URL('../', import.meta.url));
const tmp = await mkdtemp(join(tmpdir(), 'bydlak-234-'));
const output = join(tmp, 'bundle'), profile = join(tmp, 'profile');
let fixture, chrome, cdp;
let host = { focus: false, juice: 'wild', default_model: 'fixture/chat' };
const writes = [], errors = [], pending = new Map();
let id = 0;

async function until(label, fn) {
  const end = Date.now() + 10000;
  do {
    const result = await fn();
    if (result) return result;
    await delay(50);
  } while (Date.now() < end);
  throw new Error(`Timed out: ${label}`);
}
function command(method, params = {}) {
  const request = ++id;
  return new Promise((resolve, reject) => {
    const timeout = setTimeout(() => { pending.delete(request); reject(new Error(`CDP timeout: ${method}`)); }, 5000);
    pending.set(request, (message) => {
      clearTimeout(timeout);
      if (message.error) reject(new Error(message.error.message));
      else resolve(message.result);
    });
    cdp.send(JSON.stringify({ id: request, method, params }));
  });
}
async function evaluate(expression) {
  const response = await command('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
  if (response.exceptionDetails) throw new Error(response.exceptionDetails.exception?.description ?? response.exceptionDetails.text);
  return response.result.value;
}
const wait = (label, expression) => until(label, () => evaluate(expression));
const root = 'document.documentElement';
const el = (selector) => `document.querySelector(${JSON.stringify(selector)})`;
const button = (text, selector = 'button') => `[...document.querySelectorAll(${JSON.stringify(selector)})].find(b => b.getClientRects().length && (b.textContent.trim() === ${JSON.stringify(text)} || b.getAttribute('aria-label') === ${JSON.stringify(text)}))`;
const click = (expression) => wait(`click ${expression}`, `(() => { const el = ${expression}; if (!el) return false; el.click(); return true; })()`);
const view = (name) => click(button(name, 'nav[aria-label="Settings"] button'));
const heading = (name) => wait(`${name} heading`, `${el('.settings-title h1')}?.textContent === ${JSON.stringify(name)}`);
const setting = (name) => button(name, '[role="switch"]');
async function search(text) {
  await evaluate(`[...document.querySelectorAll('input[aria-label="Search settings"]')].find(e => e.getClientRects().length).focus()`);
  await command('Input.insertText', { text });
}

try {
  execFileSync(process.execPath, ['node_modules/vite/bin/vite.js', 'build', '--outDir', output], { cwd: web, timeout: 120000, stdio: 'pipe' });
  fixture = await chatFixture(output, async ({ req, pathname, json }) => {
    if (pathname === '/api/settings') {
      if (req.method === 'PUT') {
        let data = '';
        for await (const chunk of req) data += chunk;
        host = JSON.parse(data);
        writes.push(host);
      }
      json(host);
      return true;
    }
    if (pathname === '/api/secrets' && req.method === 'GET') {
      json({ secrets: [{ name: 'FIXTURE_METADATA', label: 'Fixture metadata only' }] });
      return true;
    }
    return false;
  });
  let chromeError;
  chrome = spawn(process.env.CHROMIUM || 'chromium', [
    '--headless', '--no-first-run', '--no-default-browser-check', '--disable-background-networking',
    '--disable-sync', '--disable-component-update', '--no-proxy-server',
    '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1', '--window-size=1440,960',
    '--remote-debugging-address=127.0.0.1', '--remote-debugging-port=0', `--user-data-dir=${profile}`, 'about:blank',
  ], { stdio: 'ignore' });
  chrome.on('error', (error) => { chromeError = error; });
  const port = await until('Chromium debugging port', async () => {
    if (chromeError) throw chromeError;
    if (chrome.exitCode !== null) throw new Error(`Chromium exited: ${chrome.exitCode}`);
    return (await readFile(join(profile, 'DevToolsActivePort'), 'utf8').catch(() => '')).split('\n')[0];
  });
  const [page] = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  cdp = new WebSocket(page.webSocketDebuggerUrl);
  await once(cdp, 'open');
  cdp.addEventListener('message', ({ data }) => {
    const message = JSON.parse(data);
    if (message.method === 'Runtime.exceptionThrown') errors.push(message.params.exceptionDetails);
    if (pending.has(message.id)) { pending.get(message.id)(message); pending.delete(message.id); }
  });
  await command('Runtime.enable');
  await command('Page.navigate', { url: fixture.origin });
  await click(button('Settings', '.shell-rail button'));
  await heading('General');
  assert.match(await evaluate(`getComputedStyle(${el('.settings-title h1')}).fontFamily`), /^"Source Sans 3"/);
  await wait('host settings loaded', `${setting('Focus mode')}?.getAttribute('aria-disabled') === null`);
  await click(setting('Focus mode'));
  await wait('Focus saved', `${root}.hasAttribute('data-focus') && ${setting('Focus mode')}?.getAttribute('aria-disabled') === null`);
  assert.deepEqual(writes, [{ focus: true, juice: 'wild', default_model: 'fixture/chat' }]);
  assert.equal(await evaluate(`${root}.dataset.juice`), 'off');
  assert.equal(await evaluate(`(() => { const dot = document.createElement('span'); dot.className = 'ember'; dot.style.animation = 'pulse 1s infinite'; document.body.append(dot); const name = getComputedStyle(dot).animationName; dot.remove(); return name; })()`), 'none');
  assert.equal(await evaluate(`Boolean(${setting('Background sound')})`), false);
  await click(setting('Completion sound'));
  await click(setting('Spoken responses'));
  assert.equal(await evaluate(`${setting('Completion sound')}.getAttribute('aria-checked')`), 'true');
  await click(setting('Completion sound'));
  assert.equal(await evaluate(`${setting('Completion sound')}.getAttribute('aria-checked')`), 'false');
  assert.equal(await evaluate(`${setting('Spoken responses')}.getAttribute('aria-checked')`), 'true');
  const duration = await evaluate(`(async () => {
    const audio = new OfflineAudioContext(1, 44100, 44100);
    const response = await fetch('/sounds/zubr.mp3');
    return (await audio.decodeAudioData(await response.arrayBuffer())).duration;
  })()`);
  assert.ok(duration > 6.8 && duration < 6.9);
  console.log('PASS General: persisted Focus, independent juice, notification controls');

  await click(el('.settings-appearance-link'));
  await heading('Appearance');
  assert.equal(await evaluate(`document.querySelectorAll('.theme-card').length`), 5);
  assert.equal(await evaluate(`document.querySelectorAll('.theme-chip').length`), 24);
  const preview = el('.theme-preview [role="status"]');
  await wait('default preview', `${preview}.textContent === 'Lantern · default'`);
  const palettes = new Set();
  for (const [name, theme] of [['Moss', 'moss'], ['Ember', 'ember'], ['Fog', 'fog'], ['Birch', 'birch'], ['Lantern', 'lantern']]) {
    const choice = `[...document.querySelectorAll('.theme-card')].find(b => b.querySelector('strong').textContent === '${name}')`;
    await click(choice);
    await wait(`${name} preview and selection`, `${root}.dataset.theme === '${theme}' && ${preview}.textContent.startsWith('${name}') && ${choice}.getAttribute('aria-pressed') === 'true'`);
    palettes.add(await evaluate(`getComputedStyle(${el('.theme-preview-body')}).backgroundColor`));
  }
  assert.equal(palettes.size, 5);
  await click(button('GitHub Light', '.theme-chip'));
  await wait('classic preview uses mixed colors', `${preview}.textContent === 'GitHub Light' && getComputedStyle(${el('.theme-preview-report')}).backgroundColor !== getComputedStyle(${el('.theme-preview-body')}).backgroundColor`);
  const quickTrigger = button('Theme', '.shell-title-actions button');
  await click(quickTrigger);
  await wait('quick picker sync', `${button('GitHub Light', '.theme-quick-list button')}.getAttribute('aria-pressed') === 'true'`);
  await evaluate(`${quickTrigger}.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))`);
  await wait('picker closes and restores focus', `${quickTrigger}.getAttribute('aria-expanded') === 'false' && document.activeElement === ${quickTrigger}`);
  await click(quickTrigger);
  await click(button('Nord', '.theme-quick-list button'));
  await wait('preview follows quick picker', `${preview}.textContent === 'Nord'`);
  console.log('PASS appearance: five live Wild palettes, 24 classics, quick picker sync and focus');

  const label = el('.theme-preview .wild-heading');
  const row = el('.settings-row');
  const comfortable = await evaluate(`parseFloat(getComputedStyle(${row}).paddingBlockStart)`);
  const glow = await evaluate(`getComputedStyle(${el('.theme-preview-composer')}).boxShadow`);
  const font = await evaluate(`getComputedStyle(${label}).fontFamily`);
  await click(setting('Lantern glow'));
  await click(setting('Display type for headings'));
  await click(button('compact', '.settings-segments button'));
  await click(button('12', '.settings-segments button'));
  await wait('preferences apply to preview', `${root}.dataset.density === 'compact' && getComputedStyle(${el('.theme-preview-report code')}).fontSize === '12px'`);
  assert.notEqual(await evaluate(`getComputedStyle(${el('.theme-preview-composer')}).boxShadow`), glow);
  assert.notEqual(await evaluate(`getComputedStyle(${label}).fontFamily`), font);
  assert.ok(await evaluate(`parseFloat(getComputedStyle(${row}).paddingBlockStart)`) < comfortable);
  await click(button('14', '.settings-segments button'));

  await command('Page.reload');
  await click(button('Settings', '.shell-rail button'));
  await view('Appearance');
  await heading('Appearance');
  await wait('browser preferences and theme restored', `${preview}.textContent === 'Nord' && ${root}.hasAttribute('data-no-glow') && ${root}.hasAttribute('data-no-display-headings') && ${root}.dataset.density === 'compact' && getComputedStyle(${el('.theme-preview-report code')}).fontSize === '14px'`);
  assert.equal(writes.length, 1);
  assert.equal(await evaluate(`getComputedStyle(${el('.appearance-layout')}).gridTemplateColumns.split(' ').length`), 2);
  await command('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 1, mobile: false });
  await wait('single-column narrow pane', `getComputedStyle(${el('.appearance-layout')}).gridTemplateColumns.split(' ').length === 1`);
  assert.equal(await evaluate(`${el('.appearance-layout')}.scrollWidth === ${el('.appearance-layout')}.clientWidth`), true);
  await search('density');
  await wait('narrow search finds Display rows', `${button('compact', '.settings-segments button')}?.getAttribute('aria-pressed') === 'true' && !document.querySelector('.theme-card')`);
  await view('General');
  await wait('narrow completion switch', `${setting('Completion sound')}?.getAttribute('aria-checked') === 'false'`);
  await search('no-such-setting');
  await wait('empty search', `${el('.settings-empty')}?.getClientRects().length > 0`);
  await view('Providers');
  await heading('Providers');
  await wait('Provider management preserved', `document.body.innerText.includes('Add provider')`);
  await view('Secrets vault');
  await heading('Secrets vault');
  await wait('Secrets management preserved', `document.body.innerText.includes('FIXTURE_METADATA')`);
  assert.deepEqual(fixture.errors, []);
  assert.deepEqual(errors, []);
  console.log('PASS display: live and persisted preferences, responsive layout, search, providers and secrets');
} finally {
  cdp?.close();
  if (chrome?.pid && chrome.exitCode === null && chrome.signalCode === null) {
    const exit = once(chrome, 'exit');
    chrome.kill();
    await exit;
  }
  await fixture?.close();
  await rm(tmp, { recursive: true, force: true, maxRetries: 3 });
}
