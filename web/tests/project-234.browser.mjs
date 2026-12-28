// Run from the repository root with Node 22+ and Chromium (CHROMIUM can override the binary).
import assert from 'node:assert/strict';
import { spawn, execFileSync } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { chatFixture } from './fixtures/chat-233.mjs';
import { activity, goal, plan, skills } from './fixtures/project-234.mjs';

const tmp = await mkdtemp(join(tmpdir(), 'bydlak-234-'));
const output = join(tmp, 'bundle'), profile = join(tmp, 'profile');
let fixture, chrome, cdp;
let activityResponse = activity, skillsResponse = 403, stopResponse = 409, cancelResponse = 409;

async function until(label, probe) {
  const end = Date.now() + 12000;
  do {
    const result = await probe();
    if (result) return result;
    await delay(50);
  } while (Date.now() < end);
  throw new Error(`Timed out: ${label}`);
}

let serial = 0;
async function call(method, params = {}) {
  const id = ++serial;
  const signal = AbortSignal.timeout(6000);
  return new Promise((resolve, reject) => {
    signal.addEventListener('abort', () => reject(new Error(`CDP timeout: ${method}`)), { once: true });
    cdp.addEventListener('message', function receive(event) {
      const message = JSON.parse(event.data);
      if (message.id !== id) return;
      cdp.removeEventListener('message', receive);
      if (message.error) reject(new Error(message.error.message));
      else resolve(message.result);
    }, { signal });
    cdp.send(JSON.stringify({ id, method, params }));
  });
}
async function evaluate(expression) {
  const result = await call('Runtime.evaluate', { expression, returnByValue: true });
  if (result.exceptionDetails) throw new Error(result.exceptionDetails.exception?.description ?? result.exceptionDetails.text);
  return result.result.value;
}
const wait = (label, expr) => until(label, () => evaluate(expr));
const text = (value) => `document.querySelector('.project-scroll:not([hidden])')?.textContent.includes(${JSON.stringify(value)})`;
const click = async (selector) => {
  const expression = `document.querySelector(${JSON.stringify(selector)})`;
  await wait(selector, `!!${expression}`);
  await evaluate(`${expression}.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1 }))`);
};
const button = async (value) => {
  const expression = `[...document.querySelectorAll('.project-view button')].find(b => b.offsetWidth && b.textContent.trim() === ${JSON.stringify(value)})`;
  await wait(value, `!!${expression}`);
  await evaluate(`${expression}.click()`);
};

try {
  execFileSync(process.execPath, ['node_modules/vite/bin/vite.js', 'build', '--outDir', output], {
    cwd: fileURLToPath(new URL('../', import.meta.url)), stdio: 'pipe', timeout: 120000,
  });
  fixture = await chatFixture(output, ({ pathname, json, status }) => {
    if (pathname === '/api/activity') return typeof activityResponse === 'number' ? (status(activityResponse), true) : (json(activityResponse), true);
    if (pathname === '/api/skills') return typeof skillsResponse === 'number' ? (status(skillsResponse), true) : (json({ skills: skillsResponse }), true);
    if (pathname === '/api/sessions') return json({ sessions: [{ id: 'owner', title: 'Owner chat', updated_at: 1700000000000 }, ...[...fixture.sessions.values()]
      .filter(s => s.title).map(({ id, title, updated_at }) => ({ id, title, updated_at }))] }), true;
    if (pathname === '/api/plan/7') return json(plan), true;
    if (pathname === '/api/plan/8' || pathname === '/api/plan/21') return status(404), true;
    if (pathname === '/api/runs/current/stop') return status(stopResponse), true;
    if (pathname === '/api/plan/7/cancel') return status(cancelResponse), true;
    return false;
  });
  chrome = spawn(process.env.CHROMIUM || 'chromium', [
    '--headless', '--no-first-run', '--disable-background-networking', '--no-proxy-server',
    '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1', '--window-size=1440,960',
    '--remote-debugging-address=127.0.0.1', '--remote-debugging-port=0', `--user-data-dir=${profile}`, 'about:blank',
  ], { stdio: 'ignore' });
  let launchError;
  chrome.on('error', error => { launchError = error; });
  const port = await until('Chromium debugging port', async () => {
    if (launchError) throw launchError;
    if (chrome.exitCode !== null) throw new Error(`Chromium exited: ${chrome.exitCode}`);
    return (await readFile(join(profile, 'DevToolsActivePort'), 'utf8').catch(() => '')).split('\n')[0];
  });
  const [page] = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  cdp = new WebSocket(page.webSocketDebuggerUrl);
  await Promise.race([once(cdp, 'open'), delay(5000, undefined, { ref: false }).then(() => { throw new Error('CDP connection timed out'); })]);
  await call('Page.navigate', { url: fixture.origin });
  await click('button[aria-label="Project"]');
  await wait('runs grouped by owning chat, kind and node', `${text('2 standing · 1 running')} && document.querySelectorAll('.project-run').length === 3 && ${text('Owner chat')}`);
  assert.deepEqual(await evaluate(`[...document.querySelectorAll('.project-run')].map(row => [row.querySelector('.project-run-title').textContent, row.querySelector('.project-run-meta').textContent.replace(/ · [^·]+ago$/, ''), row.querySelector('.project-run-state').textContent])`), [
    ['Owner chat', 'scheduled · plan #7 · 3 runs', 'live'],
    ['Owner chat', 'scheduled · step #8 · 1 run', 'stale'],
    ['Delegated runs', 'delegated · 1 run', 'idle'],
  ]);
  assert.equal(await evaluate(`document.querySelector('.project-runs').textContent.includes('Open owning chat')`), false);
  assert.equal(await evaluate(`document.querySelector('.project-plan-single').textContent.replace(/\\s+/g, ' ')`), `›#7${goal.replace(/\s+/g, ' ')}1 blocked`);
  assert.equal(await evaluate(`!!document.querySelector('.project-raw')`), false);
  await click('.project-all-runs');
  await wait('flat run list with outcomes', `!!document.querySelector('.project-raw [data-state="Failed"]') && document.querySelector('.project-all-runs').getAttribute('aria-expanded') === 'true'`);
  assert.equal(await evaluate(`document.querySelectorAll('.project-raw-row').length`), activity.runs.length);
  assert.equal(await evaluate(`document.querySelector('.project-raw').textContent.includes('current')`), false, 'run ids stay in tooltips');
  assert.equal(await evaluate(`document.querySelector('.project-section .project-verbatim').textContent`), goal);
  assert.equal(await evaluate(`document.querySelector('.project-section .project-verbatim button').textContent`), '#7');
  assert.equal(await evaluate(`document.querySelectorAll('.project-section .project-verbatim button').length`), 1);
  for (const state of ['Idle', 'Stale', 'Running']) await wait(state, `!!document.querySelector('.project-raw [data-state="${state}"]')`);
  await wait('neutral gate and blocked state', `${text('condition met')} && ${text('Check output gate output')} && ${text('blocked')} && ${text('test -f receipt')}`);
  assert.equal(await evaluate(`document.querySelectorAll('button[aria-label^="Stop run"]').length`), 1);
  assert.equal(await evaluate(`document.querySelectorAll('.project-view [data-spark]').length`), 0);
  const planReads = fixture.requests.filter(r => r === 'GET /api/plan/7').length;
  await click('.project-section .project-verbatim button');
  await until('resolved goal link opens plan detail', () => fixture.requests.filter(r => r === 'GET /api/plan/7').length > planReads);
  await click('button[aria-label="Project"]');
  await wait('back to Night watch', text('2 standing · 1 running'));
  const singleReads = fixture.requests.filter(r => r === 'GET /api/plan/7').length;
  await click('.project-plan-single');
  await until('a single-node plan row opens its plan', () => fixture.requests.filter(r => r === 'GET /api/plan/7').length > singleReads);
  await click('button[aria-label="Project"]');
  await wait('back to Night watch again', text('2 standing · 1 running'));

  await click('button[aria-label="Stop run current"]');
  await wait('stop failure leaves running unchanged', `${text('Could not stop current')} && ${text('2 standing · 1 running')}`);
  stopResponse = 204;
  await call('Page.enable');
  cdp.addEventListener('message', ({ data }) => {
    if (JSON.parse(data).method === 'Page.javascriptDialogOpening') void call('Page.handleJavaScriptDialog', { accept: false });
  });
  await click('button[aria-label="Stop run current"]');
  await wait('stop acceptance is not completion', `${text('Waiting for the host')} && ${text('2 standing · 1 running')}`);
  await click('button[aria-label="Cancel schedule #7"]');
  await wait('cancel failure leaves obligation intact', `${text('Could not cancel #7')} && ${text('2 standing · 1 running')}`);
  cancelResponse = 204;
  await click('button[aria-label="Cancel schedule #7"]');
  await wait('cancel acknowledgement', `${text('Schedule #7 cancelled.')} && ${text('1 standing · 1 running')}`);
  assert.equal(fixture.requests.filter(r => r === 'POST /api/runs/current/stop').length, 2);
  assert.equal(fixture.requests.filter(r => r === 'POST /api/plan/7/cancel').length, 2);

  activityResponse = 503;
  await wait('poll failure is not empty or running', `${text('Activity unavailable')} && !${text('Nothing standing · nothing running')} && !document.querySelector('.project-raw')`);
  activityResponse = { standing: [], runs: [] };
  await wait('empty activity after recovery', `${text('Nothing standing · nothing running')} && ${text('Nothing standing.')} && ${text('Add one from any chat with /recurring.')} && !!document.querySelector('.project-empty') && !document.querySelector('.project-watch-grid')`);

  await button('Skills');
  await wait('skills route unavailable', text('Skills unavailable.'));
  skillsResponse = [];
  await button('Retry');
  await wait('valid empty catalog', text('No skills available.'));
  skillsResponse = skills;
  await call('Page.reload');
  await click('button[aria-label="Project"]');
  await button('Skills');
  await wait('sections from description', `${text('Use it when')} && ${text('Not for shipping.')} && ${text('Related skills')}`);
  await click('.project-skill-section button');
  await wait('related skill selected', text('Ship a patch.'));
  await button('This repo');
  await wait('repo scope and manual flag', `${text('Manual only')} && ${text('Review local widgets.')}`);
  await evaluate(`(() => { const input = document.querySelector('[aria-label="Filter skills"]'); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, 'no match'); input.dispatchEvent(new Event('input', { bubbles: true })); })()`);
  await wait('filter empty distinct from catalog empty', text('No skills match these filters.'));

  const composer = 'textarea[aria-label="Message bydlak"]';
  const focusedDraft = (value) => `document.activeElement?.matches(${JSON.stringify(composer)}) && document.activeElement.value === ${JSON.stringify(value)}`;
  const original = await evaluate(`document.querySelector(${JSON.stringify(composer)}).closest('[role="tabpanel"]').id`);
  await click(`[role="tab"][aria-controls="${original}"]`);
  await wait('original composer focused', focusedDraft(''));
  await call('Input.insertText', { text: 'Keep my draft\nwith two  spaces.' });
  await evaluate('document.activeElement.setSelectionRange(8, 13)');
  await click('button[aria-label="Project"]');
  await evaluate(`(() => { const input = document.querySelector('[aria-label="Filter skills"]'); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, ''); input.dispatchEvent(new Event('input', { bubbles: true })); })()`);
  const edited = 'Keep my /review draft\nwith two  spaces.';
  await button('Mention in “New session”');
  await wait('mention inserts without replacing selected text', focusedDraft(edited));
  assert.equal(await evaluate(`document.activeElement.closest('[role="tabpanel"]').id`), original);
  await click('button[aria-label="Project"]');
  await button('Use in a new session');
  await wait('new session has an editable skill draft', focusedDraft('/review '));
  const created = await evaluate(`document.activeElement.closest('[role="tabpanel"]').id`);
  assert.notEqual(created, original);
  await call('Input.insertText', { text: 'the widget.' });
  await wait('user can continue the new draft', focusedDraft('/review the widget.'));
  await click(`[role="tab"][aria-controls="${original}"]`);
  await wait('original draft survives the new session', focusedDraft(edited));
  await click('button[aria-label="Project"]');
  await button('Mention in “New session”');
  await wait('the same skill can be inserted again', focusedDraft('Keep my /review /review draft\nwith two  spaces.'));
  await click(`[role="tab"][aria-controls="${created}"]`);
  await wait('new draft survives switching sessions and is ready to send explicitly', `${focusedDraft('/review the widget.')} && !!document.activeElement.closest('[role="tabpanel"]')?.querySelector('button[aria-label="Send"]:enabled')`);
  assert.deepEqual(fixture.frames.filter(({ frame }) => frame.type === 'intent'), [], 'skill actions must not send any intent');
  assert.deepEqual(fixture.errors, []);
  console.log('PASS Project Night watch, Skills, and unsent composer drafts in isolated Chromium');
} catch (error) {
  if (cdp?.readyState === WebSocket.OPEN) console.error(await evaluate('document.body.innerText.slice(0, 2500)').catch(String));
  console.error(fixture?.errors, fixture?.requests);
  throw error;
} finally {
  cdp?.close();
  if (chrome?.pid && chrome.exitCode === null && chrome.signalCode === null) {
    const exited = once(chrome, 'exit');
    chrome.kill();
    const watchdog = setTimeout(() => chrome.kill('SIGKILL'), 3000);
    await exited;
    clearTimeout(watchdog);
  }
  await fixture?.close();
  await rm(tmp, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
}
