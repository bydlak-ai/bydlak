// From the repo root: node web/tests/chat-233.browser.mjs
// Requires Node 22+, installed web dependencies, and Chromium (or CHROMIUM=/path/to/chrome).
import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { approval, chatFixture } from './fixtures/chat-233.mjs';

const web = fileURLToPath(new URL('../', import.meta.url));
const tmp = await mkdtemp(join(tmpdir(), 'bydlak-233-'));
const output = join(tmp, 'bundle'), profile = join(tmp, 'profile');
const prompt = 'Verify the split chat';
const firstDraft = 'Keep this draft in pane one';
const before = 'Stream before close';
const after = 'Received while closed; received after reopening; finished while closed.';
let fixture, chrome, cdp, chromeLog = '', phase = 'build';
const settings = { focus: false, juice: 'wild' };
const historyRuns = [];
const pending = new Map(), exceptions = [];
let id = 0;

async function until(label, fn, timeout = 10000) {
  const end = Date.now() + timeout;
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
      if (message.error) reject(new Error(`${method}: ${message.error.message}`));
      else resolve(message.result);
    });
    cdp.send(JSON.stringify({ id: request, method, params }));
  });
}
async function evaluate(expression) {
  const result = await command('Runtime.evaluate', { expression, returnByValue: true });
  if (result.exceptionDetails) throw new Error(result.exceptionDetails.exception?.description ?? result.exceptionDetails.text);
  return result.result.value;
}
const composer = 'textarea[aria-label="Message bydlak"]';
const tabs = '[role="tab"]';
const panels = '[role="tabpanel"]:not([hidden])';
const row = `.shell-session[title="${prompt}"]`;
const text = (value) => `[...document.querySelectorAll('${panels}')].some(p => p.innerText.includes(${JSON.stringify(value)}))`;
const wait = (label, expr) => until(label, () => evaluate(expr));
const observe = (label) => console.log(`PASS ${label}`);
const keys = {
  Tab: ['Tab', 9], Enter: ['Enter', 13], Delete: ['Delete', 46],
  k: ['KeyK', 75], y: ['KeyY', 89],
};
async function key(key, modifiers = 0, repeat = false) {
  const [code, windowsVirtualKeyCode] = keys[key];
  const params = { key, code, windowsVirtualKeyCode, modifiers };
  const down = key === 'Enter' ? { type: 'keyDown', text: '\r' } : { type: 'rawKeyDown' };
  await command('Input.dispatchKeyEvent', { ...params, ...down });
  if (repeat) {
    for (let i = 0; i < 3; i++) await command('Input.dispatchKeyEvent', { ...params, ...down, autoRepeat: true });
  }
  await command('Input.dispatchKeyEvent', { ...params, type: 'keyUp' });
}
async function tabTo(selector) {
  for (let i = 0; i < 100; i++) {
    if (await evaluate(`document.activeElement?.matches(${JSON.stringify(selector)})`)) return;
    await key('Tab');
  }
  throw new Error(`Unreachable by Tab: ${selector}`);
}
async function focusedComposer() {
  return wait('composer has keyboard focus', `document.activeElement.matches(${JSON.stringify(composer)}) && document.activeElement.closest('${panels}')?.id`);
}
const input = (text) => command('Input.insertText', { text });
const modifier = process.platform === 'darwin' ? 4 : 2;

try {
  const build = spawnSync(process.execPath, ['node_modules/vite/bin/vite.js', 'build', '--outDir', output], { cwd: web, encoding: 'utf8', timeout: 120000 });
  if (build.status !== 0) throw new Error(`Vite build failed: ${build.error ?? ''}\n${build.stdout ?? ''}\n${build.stderr ?? ''}`);
  fixture = await chatFixture(output, ({ pathname, json }) => {
    if (pathname === '/api/jobs/j42/tail') { json({ status: 'exited', exit_code: 0, data: '', offset: 0 }); return true; }
    if (pathname === '/api/settings') { json(settings); return true; }
    if (pathname === '/api/activity') { json({ standing: [], runs: historyRuns }); return true; }
    if (pathname === '/api/skills') { json({ skills: [{ name: 'ce-review', description: 'Review code.', scope: 'global' }] }); return true; }
    if (pathname === '/api/file') { json({ entries: [{ name: 'my file.go' }] }); return true; }
    if (pathname === '/api/commands') { json({ commands: [{ name: 'fixture', description: 'Fixture command' }] }); return true; }
    return false;
  });
  phase = 'launch Chromium';
  chrome = spawn(process.env.CHROMIUM || 'chromium', [
    '--headless', '--no-first-run', '--no-default-browser-check', '--disable-background-networking',
    '--disable-sync', '--disable-component-update', '--no-proxy-server',
    '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1', '--window-size=1440,960',
    '--remote-debugging-address=127.0.0.1', '--remote-debugging-port=0', `--user-data-dir=${profile}`, 'about:blank',
  ], { stdio: ['ignore', 'ignore', 'pipe'] });
  let launchError;
  chrome.on('error', (error) => { launchError = error; });
  chrome.stderr.on('data', (data) => { chromeLog = (chromeLog + data).slice(-6000); });
  const port = await until('Chromium debugging port', async () => {
    if (launchError) throw launchError;
    if (chrome.exitCode !== null) throw new Error(`Chromium exited: ${chrome.exitCode}`);
    return (await readFile(join(profile, 'DevToolsActivePort'), 'utf8').catch(() => '')).split('\n')[0];
  });
  const [page] = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  cdp = new WebSocket(page.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => { cdp.addEventListener('open', resolve, { once: true }); cdp.addEventListener('error', reject, { once: true }); });
  cdp.addEventListener('message', ({ data }) => {
    const message = JSON.parse(data);
    if (message.method === 'Runtime.exceptionThrown') exceptions.push(message.params.exceptionDetails);
    if (pending.has(message.id)) { pending.get(message.id)(message); pending.delete(message.id); }
  });
  await command('Runtime.enable');
  await command('Page.enable');
  const { product } = await command('Browser.getVersion');
  console.log(`${product} (headless), fixture at ${fixture.origin}`);
  await command('Page.addScriptToEvaluateOnNewDocument', { source: `(() => {
    localStorage.setItem('bydlak.settings', JSON.stringify({ completionSound: true }));
    const request = window.requestAnimationFrame.bind(window);
    const ctx = CanvasRenderingContext2D.prototype;
    const clear = ctx.clearRect, fill = ctx.fill, send = WebSocket.prototype.send;
    window.motionProbe = {
      frames: [], writes: [], colors: new Set(), fills: 0, maxFrame: 0,
      bySystem: { drift: 0, work: 0, burst: 0, snort: 0 }, starts: { drift: 0, work: 0, burst: 0, snort: 0 },
    };
    let draws = 0, inFrame = 0, last = '';
    ctx.clearRect = function (...args) {
      if (this.canvas.matches('.wild-motion-canvas')) { draws++; inFrame = 0; }
      return clear.apply(this, args);
    };
    ctx.fill = function (...args) {
      if (this.canvas.matches('.wild-motion-canvas')) {
        const system = this.canvas.dataset.system;
        motionProbe.fills++;
        motionProbe.bySystem[system]++;
        if (system !== last) motionProbe.starts[system]++;
        last = system;
        motionProbe.maxFrame = Math.max(motionProbe.maxFrame, ++inFrame);
        if (this.globalAlpha > 0) motionProbe.colors.add(this.fillStyle);
      }
      return fill.apply(this, args);
    };
    window.requestAnimationFrame = (callback) => request((time) => {
      const before = draws, start = performance.now();
      callback(time);
      if (draws !== before) motionProbe.frames.push([time, performance.now() - start]);
    });
    WebSocket.prototype.send = function (message) {
      const frame = JSON.parse(message);
      if (frame.intent?.kind === 'prompt') motionProbe.writes.push({ ghost: !!document.querySelector('.chat-motion-ghost') });
      return send.call(this, message);
    };
  })();` });
  await command('Page.navigate', { url: fixture.origin });

  phase = 'keyboard new and split';
  await wait('new-session screen', `[...document.querySelectorAll('${panels} h1')].some(h => h.textContent === 'What’s the job?')`);
  await until('initial session', () => fixture.sessions.size === 1);
  const king = 'button[aria-label="Make the bison snort"]';
  const canvas = '.wild-motion-canvas';
  const query = (selector) => `document.querySelector(${JSON.stringify(selector)})`;
  const idle = `!${query(canvas + ':not([hidden])')} && !${query('.chat-motion-ghost')}`;
  // Only the ambient New session drift, or nothing: no work, burst or snort.
  const ambient = `(!${query(canvas + ':not([hidden])')} || ${query(canvas)}.dataset.system === 'drift') && !${query('.chat-motion-ghost')}`;
  const effects = `(motionProbe.bySystem.work + motionProbe.bySystem.burst + motionProbe.bySystem.snort)`;
  const snort = () => evaluate(`${query(king)}.click()`);
  await wait('mascot button is present', `!!${query(king)}`);
  await wait('New session drift rises inside the pane', `${query(canvas)}?.dataset.system === 'drift' && ${query(canvas)}.hasAttribute('data-in-pane') && motionProbe.bySystem.drift > 0`);
  assert.equal(await evaluate(effects), 0, 'hydration plays nothing but the ambient drift');
  await tabTo(king);
  await key('Enter');
  await wait('snort paints particles and hops', `motionProbe.bySystem.snort > 0 && ${query(king)}.getAnimations().length === 1`);
  assert.equal(await evaluate(`document.querySelectorAll('${canvas}').length`), 1);
  assert.equal(await evaluate(`getComputedStyle(${query(canvas)}).pointerEvents`), 'none');
  for (let i = 0; i < 4; i++) await snort();
  await wait('snort spam settles back to the drift', `${query(canvas)}.dataset.system === 'drift'`);
  assert.ok(await evaluate('motionProbe.maxFrame') <= 24, 'drift plus snort dust stay within 24 sparks');
  await command('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-reduced-motion', value: 'reduce' }] });
  await wait('live reduced-motion cancels snort and drift', `${idle} && ${query(king)}.getAnimations().length === 0 && document.documentElement.dataset.juice === 'off'`);
  const beforeOff = await evaluate('motionProbe.fills');
  await snort();
  await delay(300);
  assert.equal(await evaluate('motionProbe.fills'), beforeOff, 'nothing draws under reduced motion');
  const snortsOff = await evaluate('motionProbe.bySystem.snort');
  await command('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-reduced-motion', value: 'no-preference' }] });
  await wait('reduced motion lifted and the drift resumes', `document.documentElement.dataset.juice === 'wild' && ${query(canvas)}.dataset.system === 'drift'`);
  assert.equal(await evaluate('motionProbe.bySystem.snort'), snortsOff, 'off work must not play after preferences change');
  await snort();
  await wait('visible snort restarted', `motionProbe.bySystem.snort > ${snortsOff}`);
  await evaluate(`Object.defineProperty(document, 'hidden', { value: true, configurable: true }); document.dispatchEvent(new Event('visibilitychange'))`);
  await wait('hidden cancels current effects', `${idle} && ${query(king)}.getAnimations().length === 0`);
  const snortsHidden = await evaluate('motionProbe.bySystem.snort');
  await snort();
  await evaluate(`delete document.hidden; document.dispatchEvent(new Event('visibilitychange'))`);
  await wait('the drift resumes on return', `${query(canvas)}.dataset.system === 'drift' && !${query(canvas)}.hidden`);
  assert.equal(await evaluate('motionProbe.bySystem.snort'), snortsHidden, 'hidden work must not replay on return');
  assert.equal(await evaluate(`${query(king)}.getAnimations().length`), 0);
  observe('Ambient drift, keyboard snort, single non-interactive canvas, live reduced-motion and visibility cancellation');
  await tabTo('button[aria-label="New session"]');
  await key('Enter');
  await until('second session', () => fixture.sessions.size === 2);
  const left = await focusedComposer();
  await input(firstDraft);
  await tabTo('button[aria-label="Split pane right"]');
  await key('Enter');
  await until('third session', () => fixture.sessions.size === 3);
  const right = await focusedComposer();
  await wait('split composer renders fixture model', `document.getElementById('${right}').innerText.includes('fixture/chat')`);
  assert.notEqual(left, right);
  assert.equal(await evaluate(`document.querySelector('#${left} textarea').value`), firstDraft);
  assert.equal(await evaluate('document.activeElement.value'), '');
  assert.equal(await evaluate(`document.querySelectorAll('${panels}').length`), 2);
  assert.ok(await evaluate(`document.getElementById('${left}').getBoundingClientRect().right <= document.getElementById('${right}').getBoundingClientRect().left + 1`));
  observe('New session and Split pane right activated by Tab/Enter; left draft survived, right composer focused');

  phase = 'inline completions';
  await input('Please  check');
  await evaluate('document.activeElement.setSelectionRange(7, 7)');
  await input('/ce-r');
  await wait('inline skill', `document.querySelector('#${right} .cmd-name')?.textContent === '/ce-review'`);
  await key('Tab');
  await wait('skill picked', `document.activeElement.value === 'Please /ce-review check'`);
  await evaluate('document.activeElement.setSelectionRange(17,17)');
  await input(' @my');
  await wait('inline file', `document.querySelector('#${right} .cmd-name')?.textContent === '@my file.go'`);
  await key('Tab');
  await wait('draft preserved', `document.activeElement.value === 'Please /ce-review @"my file.go" check'`);
  await evaluate('document.activeElement.select()');
  phase = 'send and approval';
  await input(prompt);
  assert.equal(await evaluate('document.activeElement.value'), prompt);
  const intents = () => fixture.frames.filter(({ frame }) => frame.type === 'intent');
  assert.equal(intents().length, 0, 'draft must not send');
  const forestBottom = await evaluate(`document.querySelector('#${right} .chat-forest').getBoundingClientRect().bottom`);
  await key('Enter', 0, true);
  const session = await until('prompt reached fixture', () => [...fixture.sessions.values()].find((s) => s.title === prompt));
  assert.equal(session.id, 'session-3', 'send belongs to the new split session');
  assert.deepEqual(await evaluate('motionProbe.writes'), [{ ghost: false }], 'transport precedes the launch');
  await wait('first accepted send launched', `!!document.querySelector('#${right} .chat-motion-ghost')`);
  assert.ok(await evaluate(`document.querySelector('#${right} .chat-composer').getAnimations().length > 0`), 'composer is gliding');
  assert.equal(await evaluate(`document.querySelector('#${right} .chat-forest').getBoundingClientRect().bottom`), forestBottom);
  assert.equal(await evaluate('typeof document.startViewTransition'), 'function');
  await wait('approval panel and pre-close delta', `${text('Fixture requests approval')} && ${text('Stream before close')}`);
  assert.equal(await evaluate('document.activeElement.value'), '');
  assert.deepEqual(intents(), [{ session: session.id, frame: { type: 'intent', intent: { kind: 'prompt', data: { text: prompt } } } }]);
  observe('Enter plus three repeated keydowns sent one prompt; composer cleared and streamed text rendered');
  await key('y');
  await until('approval received', () => session.approved);
  await wait('approval prompt dismissed', `!(${text('Fixture requests approval')}) && !!document.querySelector('#${right} button[aria-label="Stop"]')`);
  assert.deepEqual(intents().map(({ frame }) => frame.intent).at(-1), { kind: 'approval_response', data: approval });
  await wait('working sparks rise from the message box', `${query(canvas)}.dataset.system === 'work' && !${query(canvas)}.hasAttribute('data-in-pane')`);
  const working = await evaluate('motionProbe.bySystem.work');
  await wait('working sparks keep rising', `motionProbe.bySystem.work > ${working} && ${query(canvas)}.dataset.system === 'work'`);
  assert.equal(await evaluate('motionProbe.starts.burst'), 0, 'no burst while the turn runs');
  assert.deepEqual(await evaluate(`[...document.querySelectorAll('#${right} .shimmer')].map(e => e.closest('.chat-composer-working') ? 'composer' : e.className)`),
    ['composer'], 'only the live Working line shimmers');
  assert.deepEqual(await evaluate(`[...document.querySelectorAll('#${right} .chat-thread *')].filter(e => !['none', 'spin'].includes(getComputedStyle(e).animationName)).map(e => e.className)`),
    [], 'nothing in the thread pulses or blinks while the turn runs');
  observe(`y acknowledged ${approval.request_id} with approved=true; turn still running with working sparks`);

  const liveTab = `${tabs}[aria-controls="${right}"]`;
  async function closeRunning() {
    await tabTo(liveTab);
    await key('Delete');
    await wait('running tab removed from strip', `!document.querySelector(${JSON.stringify(liveTab)})`);
    await wait('closed directory entry remains live, not open', `!!document.querySelector('${row} .shell-session-live') && !document.querySelector('${row} .shell-session-open')`);
    assert.equal(fixture.subscribers(session), 1, 'closed tab must keep receiving events until the turn settles');
    assert.equal(session.active, true);
    assert.equal(intents().length, 2);
  }
  async function reopen() {
    await key('k', modifier);
    await wait('search shortcut moves focus', `document.activeElement.getAttribute('aria-label') === 'Filter sessions'`);
    if (await evaluate('document.activeElement.value') === '') await input(prompt);
    await tabTo(row);
    await key('Enter');
    await wait('directory shows session open', `!!document.querySelector('${row} .shell-session-open')`);
  }

  phase = 'close and reopen while streaming';
  await closeRunning();
  fixture.delta(session, 'Received while closed');
  await reopen();
  await wait('live transcript includes both sides of the tool call', `${text(before)} && ${text('Received while closed')}`);
  assert.equal(fixture.frames.filter(({ frame }) => frame.type === 'open' && frame.session_id === session.id).length, 0);
  fixture.delta(session, '; received after reopening');
  await wait('reopened chat continues streaming', text('received after reopening'));
  observe('Delete removed the running tab without stop or disconnect; keyboard reopen retained parked output and accepted new deltas');

  phase = 'reopen persisted transcript';
  await closeRunning();
  fixture.delta(session, '; finished while closed.');
  fixture.finish(session);
  await until('settled parked connection released', () => fixture.subscribers(session) === 0);
  await wait('completed session no longer marked live', `!document.querySelector('${row} .shell-session-live')`);
  const replay = `GET /api/sessions/${session.id}/events`;
  const priorReads = fixture.requests.filter((r) => r === replay).length;
  await wait('no decorative work before replay', ambient);
  const beforeReplay = await evaluate(effects);
  assert.equal(await evaluate('motionProbe.starts.burst'), 0, 'a turn finished off screen has no burst');
  await reopen();
  await wait('persisted transcript contains all deltas', `${text(before)} && ${text(after)}`);
  assert.equal(await evaluate(`document.querySelector('${panels}').innerText.split(/\\nYou\\n/).length - 1`), 1, 'one user message in the transcript');
  for (const segment of [before, after]) {
    assert.equal(await evaluate(`document.querySelector('${panels}').innerText.split(${JSON.stringify(segment)}).length - 1`), 1);
  }
  await until('rebound to the saved session', () => fixture.subscribers(session) === 1);
  assert.ok(fixture.requests.filter((r) => r === replay).length > priorReads, 'reopen must fetch saved events');
  assert.equal(fixture.frames.filter(({ frame }) => frame.type === 'open' && frame.session_id === session.id).length, 1);
  assert.equal(fixture.sessions.size, 3, 'reopen must not mint another session');
  assert.equal(await evaluate(`document.querySelector('#${left} textarea').value`), firstDraft);
  assert.equal(await evaluate(`document.querySelectorAll('${panels}').length`), 1, 'closed empty split collapsed');
  assert.deepEqual(intents().map(({ frame }) => frame.intent.kind), ['prompt', 'approval_response']);
  assert.deepEqual(fixture.errors, []);
  assert.deepEqual(exceptions, []);
  await delay(300);
  assert.equal(await evaluate(effects), beforeReplay, 'transcript replay must not paint');
  assert.equal(await evaluate('motionProbe.starts.burst'), 0, 'replay must not burst');
  assert.equal(await evaluate(idle), true);
  observe('After completion off-tab, replay restored output without duplicate transport or animation');

  phase = 'narrow slash-open launch';
  await command('Emulation.setDeviceMetricsOverride', { width: 640, height: 800, deviceScaleFactor: 1, mobile: false });
  await evaluate(`Object.defineProperty(document, 'startViewTransition', { value: undefined }); motionProbe.frames.length = 0; motionProbe.colors.clear()`);
  await evaluate(`document.querySelector('button[aria-label="New session"]').click()`);
  const narrow = await focusedComposer();
  await input('/fixture');
  await wait('exact command loaded from catalog', `document.querySelector('#${narrow} .chat-command-inline')?.textContent.includes('Fixture command')`);
  await key('Enter');
  await until('slash prompt sent', () => intents().some(({ frame }) => frame.intent.data.text === '/fixture'));
  await wait('slash list folds independently', `!!document.querySelector('#${narrow} .chat-command-inline.chat-motion-ghost')`);
  assert.equal(await evaluate(`!!document.querySelector('#${narrow} .chat-session-header')`), true);
  assert.equal(await evaluate(`document.querySelector('#${narrow} textarea').value`), '');
  await wait('launch ended', `!${query('.chat-motion-ghost')}`);
  await wait('slash approval shown', text('Fixture requests approval'));
  await key('y');
  const slash = await until('slash turn approved', () => [...fixture.sessions.values()].find((s) => s.title === '/fixture' && s.approved));
  await wait('working sparks during the slash turn', `${query(canvas)}.dataset.system === 'work'`);
  await delay(1000);
  const metrics = await evaluate(`(() => {
    const frames = motionProbe.frames;
    const gaps = frames.slice(1).map(([time], i) => time - frames[i][0]).sort((a,b) => a-b);
    const p95 = (values) => values[Math.floor((values.length - 1) * .95)];
    return { frames: frames.length, gapP95ms: p95(gaps), drawP95ms: p95(frames.map(f => f[1]).sort((a,b) => a-b)), colors: [...motionProbe.colors] };
  })()`);
  assert.ok(metrics.frames >= 12, JSON.stringify(metrics));
  // Every spark is painted from a theme token (resolved the way the engine
  // does, then normalised the way a canvas reports fillStyle).
  const tokenColors = await evaluate(`(() => {
    const probe = document.createElement('i'), ctx = document.createElement('canvas').getContext('2d');
    document.documentElement.append(probe);
    const out = ['--accent', '--accent-hover', '--text', '--muted'].map((token) => {
      probe.style.color = 'var(' + token + ')';
      ctx.fillStyle = getComputedStyle(probe).color;
      return ctx.fillStyle;
    });
    probe.remove();
    return out;
  })()`);
  assert.ok(metrics.colors.length >= 1 && metrics.colors.every((color) => tokenColors.includes(color)),
    `sparks use the theme tokens: ${JSON.stringify({ drawn: metrics.colors, tokens: tokenColors })}`);
  assert.equal(await evaluate('motionProbe.starts.burst'), 0);
  fixture.delta(slash, 'Slash answer.');
  fixture.finish(slash);
  await wait('answered end line', `document.querySelector('#${narrow} .chat-turn-end')?.innerText.includes('Answered')`);
  await wait('completion burst on the live answer', 'motionProbe.starts.burst === 1');
  await wait('burst ends and nothing keeps running', idle);
  const burstFills = await evaluate('motionProbe.bySystem.burst');
  await delay(700);
  assert.equal(await evaluate('motionProbe.bySystem.burst'), burstFills, 'the burst never loops');
  assert.equal(await evaluate('motionProbe.starts.burst'), 1, 'the burst plays once');
  assert.ok(await evaluate('motionProbe.maxFrame') <= 24, 'never more than 24 sparks on screen');
  observe(`Narrow slash-open launch without View Transitions; working sparks until a single completion burst; measured ${JSON.stringify({ ...metrics, maxFrame: await evaluate('motionProbe.maxFrame') })}`);
  assert.deepEqual(fixture.errors, []);
  assert.deepEqual(exceptions, []);

  phase = 'background completion without desktop permission';
  await evaluate(`window.clips = []; const startClip = AudioBufferSourceNode.prototype.start;
    AudioBufferSourceNode.prototype.start = function(at, offset, duration) {
      window.clips.push({ offset, duration, available: this.buffer.duration });
      return startClip.call(this, at, offset, duration);
    };
    Object.defineProperty(document, 'hidden', { value: true, configurable: true }); document.dispatchEvent(new Event('visibilitychange'))`);
  fixture.background(slash, 'j42');
  await wait('last job reported while hidden', text('Background work finished'));
  await wait('background sound started', 'window.clips.length === 1');
  const [clip] = await evaluate('window.clips');
  assert.equal(clip.duration, 1.2);
  assert.ok(clip.offset >= 0 && clip.offset + clip.duration <= clip.available);
  await evaluate('delete document.hidden; document.dispatchEvent(new Event("visibilitychange"))');
  observe('Last background job produced a chat message and a żubr excerpt while hidden');
  phase = 'focus mode';
  settings.focus = true;
  await evaluate(`localStorage.setItem('bydlak.motion', JSON.stringify({ focus: true, juice: 'wild' }))`);
  await command('Emulation.clearDeviceMetricsOverride');
  await command('Page.navigate', { url: fixture.origin });
  await wait('new-session screen in Focus', `document.documentElement.dataset.juice === 'off' && [...document.querySelectorAll('${panels} h1')].some(h => h.textContent === 'What’s the job?')`);
  const focused = await focusedComposer();
  const longPrompt = 'Focus turn ' + 'with details '.repeat(80) + 'end';
  await input(longPrompt);
  await key('Enter');
  await wait('Focus approval shown', text('Fixture requests approval'));
  await key('y');
  const quiet = await until('Focus turn approved', () => [...fixture.sessions.values()].find((s) => s.title === longPrompt && s.approved));
  await wait('Focus turn working', `!!document.querySelector('#${focused} .chat-composer-working-dot')`);
  assert.deepEqual(await evaluate(`(() => { const dot = document.querySelector('#${focused} .chat-composer-working-dot'); const ring = getComputedStyle(dot, '::after'); return [dot.classList.contains('ember'), ring.display, getComputedStyle(dot).animationName]; })()`),
    [true, 'none', 'none'], 'Focus keeps a steady live dot');
  const toggle = `document.querySelector('#${focused} button[aria-label="Expand prompt"]')`;
  await wait('long prompt folded', `${toggle}?.getAttribute('aria-expanded') === 'false'`);
  assert.ok(await evaluate(`${toggle}.getBoundingClientRect().height <= 26`));
  await evaluate(`${toggle}.click()`);
  const collapse = `document.querySelector('#${focused} button[aria-label="Collapse prompt"]')`;
  await wait('explicit expand', `${collapse}?.getAttribute('aria-expanded') === 'true'`);
  await evaluate(`${collapse}.click()`);
  await wait('fold again', `!!${toggle}`);
  fixture.finish(quiet);
  await wait('Focus answered', `document.querySelector('#${focused} .chat-turn-end')?.innerText.includes('Answered')`);
  await delay(400);
  assert.equal(await evaluate('motionProbe.fills'), 0, 'Focus draws no drift, sparks or burst');
  assert.equal(await evaluate(`document.querySelector('#${focused} .chat-composer').getAnimations().length`), 0);
  await evaluate(`window.clips = []; const startClip = AudioBufferSourceNode.prototype.start;
    AudioBufferSourceNode.prototype.start = function(...args) { window.clips.push(args[2]); return startClip.apply(this, args); }`);
  fixture.notice(quiet, 'Checks passed overnight');
  await wait('scheduled report visible', text('Checks passed overnight'));
  await wait('report sound started', 'window.clips.length === 1');
  assert.deepEqual(await evaluate('window.clips'), [1.2]);
  observe('Focus mode: no drift, working sparks or completion burst; the live dot holds still');

  phase = 'sidebar history';
  for (const [id, title, daysAgo] of [
    ['history-live', 'Long-running chat', 14], ['history-week', 'Earlier this week', 3], ['history-old', 'Archived planning', 15],
  ]) {
    fixture.sessions.set(id, { id, title, updated_at: Date.now() - daysAgo * 86400000 });
  }
  historyRuns.push({ kind: 'delegate', id: 'history-child', chat: 'history-live', active: true, updated_at: Date.now() });
  const historyButton = query('.shell-history');
  const groups = (selector) => `[...document.querySelectorAll(${JSON.stringify(selector)})].map(h => h.textContent).join(', ')`;
  const labels = "'Live, Today, This week, Older'";
  await wait('sidebar shows all four groups', `${groups('.shell-session-group h3')} === ${labels}`);
  assert.ok(await evaluate(`!!document.querySelector('.shell-session[title="Archived planning"]')`));
  assert.equal(await evaluate(`${historyButton}.textContent.trim()`), 'All sessions');
  await tabTo('.shell-history');
  await key('Enter');
  await wait('history shows the same four groups', `${groups(`${panels} h3`)} === ${labels}`);
  await wait('history explains why the older owner is Live', `${text('Long-running chat')} && ${text('1 live sub-agent')} && ${text('Archived planning')}`);
  for (const [label, title] of [['Live', 'Long-running chat'], ['This week', 'Earlier this week'], ['Older', 'Archived planning']]) {
    for (const selector of ['.shell-session-group h3', `${panels} h3`]) {
      assert.ok(await evaluate(`[...document.querySelectorAll(${JSON.stringify(selector)})].find(h => h.textContent === ${JSON.stringify(label)}).parentElement.innerText.includes(${JSON.stringify(title)})`));
    }
  }
  await command('Emulation.setDeviceMetricsOverride', { width: 640, height: 800, deviceScaleFactor: 1, mobile: false });
  await evaluate(`${query('button[aria-label="Show sessions"]')}.click()`);
  assert.equal(await evaluate(`${query('#shell-sessions')}.hidden`), false);
  await evaluate(`${historyButton}.click()`);
  await wait('history visible and mobile drawer closed', `${query('#shell-sessions')}.hidden && ${groups(`${panels} h3`)} === ${labels}`);
  observe('Sidebar and history share four ordered session groups on desktop and mobile');
  assert.deepEqual(fixture.errors, []);
  assert.deepEqual(exceptions, []);
} catch (error) {
  console.error(`FAIL ${phase}:`, error);
  if (fixture) console.error(JSON.stringify({ frames: fixture.frames, requests: [...new Set(fixture.requests)], fixtureErrors: fixture.errors, exceptions }, null, 2));
  if (cdp?.readyState === WebSocket.OPEN) {
    console.error(await evaluate(`({ focus: document.activeElement?.outerHTML.slice(0, 250), page: document.body?.innerText.slice(0, 2400) })`).catch(String));
  } else if (chromeLog) console.error(chromeLog);
  process.exitCode = 1;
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
