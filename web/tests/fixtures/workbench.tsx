import ReactDOM from 'react-dom/client';
import { RunView } from '../../src/components/RunView';
import '../../src/index.css';

const run = { session: 'fixture run/1', label: 'Workbench fixture' };
const report = 'PASS is just report text.\n  Indentation stays intact.';
const errors: number[] = [];
const opened: string[] = [];
const runRow = { id: run.session, chat: 'parent', kind: 'scheduled', node: 31, active: true, stale: true, updated_at: 1700000000000 };
const fixture = {
  activity: { standing: [], runs: [runRow] },
  activityCode: 200,
  replayCode: 200,
  events: [
    { seq: 1, type: 'assistant', tool_calls: [
      { ID: 'command', Name: 'bash', Args: { command: 'go test ./...' } },
      { ID: 'surface', Name: 'show', Args: {} },
    ] },
    { seq: 2, type: 'tool_result', call_id: 'command', content: report, details: { job: 'j-fixture' } },
    { seq: 3, type: 'tool_result', call_id: 'surface', details: { surface: { kind: 'screencast', path: 'fixture-stream', title: 'Recorded browser' } } },
    { seq: 4, type: 'turn_state', state: 'error' },
  ],
  evidence: { status: 'failed', command: ['go', 'test', './...'], tree: '0123456789abcdef', reason: 'exit status 1' },
  evidenceCode: 200,
  stopCode: 403,
  requests: [] as string[], errors, opened,
  busy: false,
};
Object.assign(window, {fixture});
window.fetch = async (input, init) => {
  const url = String(input), method = init?.method ?? 'GET';
  fixture.requests.push(`${method} ${url}`);
  if (method === 'GET') {
    if (url === '/api/activity') return reply(fixture.activityCode, fixture.activity);
    if (url === '/api/evidence') return reply(fixture.evidenceCode, fixture.evidence);
    if (url === `/api/sessions/${encodeURIComponent(run.session)}/events`) return reply(fixture.replayCode, { events: fixture.events });
  }
  if (method === 'POST' && url === `/api/runs/${encodeURIComponent(run.session)}/stop`) {
    await new Promise(resolve => setTimeout(resolve, 100));
    return new Response(null, { status: fixture.stopCode });
  }
  errors.push(1);
  return new Response(null, { status: 404 });
};
function reply(status: number, body: unknown) {
  return status === 200 ? Response.json(body) : new Response(null, { status });
}
const root = ReactDOM.createRoot(document.getElementById('root')!);
root.render(<div className="flex h-dvh">
  <RunView run={run} active onBusy={busy => { fixture.busy = busy; }}
    onOpenWorkspaceTerminal={() => opened.push('terminal')}
    onOpenWorkspaceBrowser={() => opened.push('browser')}
    onOpenTerminal={term => opened.push(JSON.stringify(term))}
    onOpenSurface={surface => opened.push(JSON.stringify(surface))}
  />
</div>);
