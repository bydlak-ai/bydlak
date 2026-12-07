// From the repo root: node web/tests/workbench.browser.mjs
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { createServer } from 'vite';

const profile = await mkdtemp(join(tmpdir(), 'bydlak-workbench-'));
let vite, chrome, cdp;
const waits = new Map();
let id = 0;
async function until(label, check) {
  const end = Date.now() + 12000;
  do {
    if (await check()) return;
    await delay(50);
  } while (Date.now() < end);
  throw new Error(`Timed out: ${label}`);
}
function command(method, params = {}) {
  const key = ++id;
  return new Promise((resolve, reject) => {
    const timeout = setTimeout(() => { waits.delete(key); reject(new Error(method)); }, 5000);
    waits.set(key, ({ result, error }) => {
      clearTimeout(timeout);
      if (error) reject(new Error(error.message));
      else resolve(result);
    });
    cdp.send(JSON.stringify({ id: key, method, params }));
  });
}
async function evaluate(expression) {
  const { result, exceptionDetails } = await command('Runtime.evaluate', { expression, returnByValue: true });
  if (exceptionDetails) throw new Error(exceptionDetails.exception?.description ?? exceptionDetails.text);
  return result.value;
}
const text = (value) => `document.body.innerText.includes(${JSON.stringify(value)})`;
const button = (label) => `[...document.querySelectorAll('button')].find(b => (b.getAttribute('aria-label') || b.textContent.trim()) === ${JSON.stringify(label)})`;
const click = (label) => evaluate(`${button(label)}.click()`);
const see = (value) => until(value, () => evaluate(text(value)));
const refresh = () => click('Refresh worktree evidence');

try {
  vite = await createServer({ root: fileURLToPath(new URL('../', import.meta.url)), server: { host: '127.0.0.1', port: 0 }, logLevel: 'error' });
  await vite.listen();
  const origin = vite.resolvedUrls.local[0];
  chrome = spawn(process.env.CHROMIUM || 'chromium', [
    '--headless', '--no-first-run', '--disable-background-networking', '--no-proxy-server',
    '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1', '--remote-debugging-port=0',
    `--user-data-dir=${profile}`, 'about:blank',
  ], { stdio: 'ignore' });
  let launchError, port;
  chrome.on('error', (error) => { launchError = error; });
  await until('Chromium debugging port', async () => {
    if (launchError) throw launchError;
    if (chrome.exitCode !== null) throw new Error(`Chromium exited: ${chrome.exitCode}`);
    return port = (await readFile(join(profile, 'DevToolsActivePort'), 'utf8').catch(() => '')).split('\n')[0];
  });
  const [page] = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  cdp = new WebSocket(page.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    cdp.addEventListener('open', resolve, { once: true });
    cdp.addEventListener('error', reject, { once: true });
  });
  cdp.addEventListener('message', ({ data }) => {
    const message = JSON.parse(data);
    waits.get(message.id)?.(message);
    waits.delete(message.id);
  });
  const resize = (width) => command('Emulation.setDeviceMetricsOverride', { width, height: 960, deviceScaleFactor: 1, mobile: false });
  await resize(1440);
  await command('Page.navigate', { url: `${origin}tests/fixtures/workbench.html` });
  await see('Workbench fixture');
  await see('Watching transcript');
  await see('Schedule no longer standing');
  await see('Running');
  await see('Turn failed');
  await see('PASS is just report text.');
  assert.ok(await evaluate(`document.querySelector('.workbench-transcript pre').textContent === 'PASS is just report text.\\n  Indentation stays intact.'`));
  assert.deepEqual(await evaluate('fixture.opened'), [], 'replay must not open surfaces');
  await click('Open terminal');
  await click('Open browser');
  await evaluate(`document.querySelector('[title="Open as terminal tab"]').click()`);
  await evaluate(`document.querySelector('button[title="Open in a panel"]').click()`);
  assert.deepEqual(await evaluate('fixture.opened'), [
    'terminal', 'browser',
    JSON.stringify({ kind: 'job', job: 'j-fixture', command: 'go test ./...' }),
    JSON.stringify({ kind: 'screencast', path: 'fixture-stream', title: 'Recorded browser' }),
  ]);
  assert.equal(await evaluate('!!document.querySelector("textarea, input")'), false);
  assert.equal(await evaluate(text('Take over')), false);

  await evaluate('document.querySelector("summary").click()');
  await see('exit status 1');
  assert.ok(await evaluate(text('["go","test","./..."]')));
  assert.ok(await evaluate(text('0123456789abcdef')));
  await evaluate(`fixture.evidence = { status: 'passed', tree: '0123456789abcdef', command: ['go', 'test', './...'] }`);
  await refresh();
  await see('passed');
  await evaluate(`fixture.evidence = { status: 'not checked', tree: 'fedcba9876543210', reason: 'tree changed since check' }`);
  await refresh();
  await see('tree changed since check');
  await see('not checked');
  assert.equal(await evaluate(text('passed')), false);
  assert.equal(await evaluate(text('0123456789abcdef')), false);
  assert.equal(await evaluate(text('exit status 1')), false);
  await evaluate(`fixture.evidence = { status: 'blocked', reason: 'command not available' }`);
  await refresh();
  await see('command not available');
  await see('blocked');
  await evaluate('fixture.evidenceCode = 404');
  await refresh();
  await see('Could not read worktree evidence');
  assert.equal(await evaluate(text('blocked')), false);
  assert.equal(await evaluate(text('command not available')), false);
  await resize(320);
  assert.ok(await evaluate('document.documentElement.scrollWidth <= innerWidth'));
  assert.ok(await evaluate(`${button('Open browser')}.getBoundingClientRect().right <= innerWidth`));

  await evaluate(`{ const stop = ${button('Stop run')}; stop.click(); stop.click(); }`);
  await see('Could not stop run');
  assert.ok(await evaluate(text('Running')));
  const post = 'POST /api/runs/fixture%20run%2F1/stop';
  assert.deepEqual(await evaluate('fixture.requests.filter(r => r.startsWith("POST"))'), [post]);
  await evaluate('fixture.stopCode = 204');
  await click('Stop run');
  await see('Stop requested');
  assert.ok(await evaluate(text('Running')));
  assert.ok(await evaluate('fixture.busy'));
  await evaluate('fixture.activity.runs[0].active = false');
  await see('Not running');
  assert.equal(await evaluate(`!!${button('Stop run')}`), false);

  await evaluate(`fixture.activity.runs = [{ ...fixture.activity.runs[0], id: 'another run', active: true }]`);
  await see('Run not listed in recent activity');
  assert.equal(await evaluate(`!!${button('Stop run')}`), false);
  assert.equal(await evaluate(text('Not running')), false);
  await evaluate('fixture.activityCode = 503; fixture.replayCode = 404');
  await see('Run status unavailable');
  await see('Transcript unavailable');
  assert.equal(await evaluate(`!!${button('Stop run')}`), false);
  assert.deepEqual(await evaluate('fixture.requests.filter(r => r.startsWith("POST"))'), [post, post]);
  assert.deepEqual(await evaluate('fixture.errors'), []);
  console.log('PASS workbench: desktop/narrow, workspace tools, failed and acknowledged stop, idle, stale/failed/blocked/unavailable evidence, unavailable activity and replay');
} finally {
  cdp?.close();
  if (chrome?.pid && chrome.exitCode === null && chrome.signalCode === null) {
    const closed = once(chrome, 'exit');
    chrome.kill();
    await closed;
  }
  await vite?.close();
  await rm(profile, { recursive: true, force: true, maxRetries: 5 });
}
