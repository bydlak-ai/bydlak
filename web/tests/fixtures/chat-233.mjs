import { createHash } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { extname, join } from 'node:path';

const model = { id: 'fixture/chat', name: 'Fixture Chat', context_length: 8192 };
const call = { ID: 'fixture-tool', Name: 'read', Args: { path: 'fixture.txt' } };
export const approval = { request_id: 'fixture-approval', approved: true };
const mime = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.woff2': 'font/woff2' };

// Only the small unfragmented text and control frames used by this fixture.
function websocket(req, socket, head, receive, errors) {
  const accept = createHash('sha1').update(req.headers['sec-websocket-key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
  socket.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\n\r\n`);
  function write(op, payload) {
    const size = payload.length;
    if (size >= 65536) throw new Error('Oversized fixture response');
    const header = size < 126 ? Buffer.from([0x80 | op, size]) : Buffer.from([0x80 | op, 126, size >> 8, size & 255]);
    if (!socket.destroyed) socket.write(Buffer.concat([header, payload]));
  }
  const send = (frame) => write(1, Buffer.from(JSON.stringify(frame)));
  let pending = Buffer.alloc(0);
  function drain(chunk) {
    pending = Buffer.concat([pending, chunk]);
    try {
      while (pending.length >= 2) {
        const op = pending[0] & 15;
        let size = pending[1] & 127;
        let offset = 2;
        if (!(pending[0] & 128) || !(pending[1] & 128) || size === 127) throw new Error('Unsupported fixture frame');
        if (size === 126) {
          if (pending.length < 4) return;
          size = pending.readUInt16BE(2);
          offset = 4;
        }
        if (pending.length < offset + 4 + size) return;
        const payload = pending.subarray(offset + 4, offset + 4 + size);
        for (let i = 0; i < size; i++) payload[i] ^= pending[offset + i % 4];
        pending = pending.subarray(offset + 4 + size);
        if (op === 8) { write(8, payload); socket.end(); return; }
        if (op === 9) write(10, payload);
        else if (op === 1) receive(JSON.parse(payload.toString()), send);
        else throw new Error(`Unexpected fixture opcode ${op}`);
      }
    } catch (error) {
      errors.push(String(error));
      socket.destroy();
    }
  }
  socket.on('data', drain);
  socket.on('error', (error) => { if (error.code !== 'ECONNRESET') errors.push(String(error)); });
  drain(head);
}

export async function chatFixture(root, handleApi = () => false) {
  const sessions = new Map(), peers = new Set(), sockets = new Set();
  const frames = [], requests = [], errors = [];
  let nextId = 0;
  function emit(session, kind, data) {
    for (const peer of peers) {
      if (peer.session === session) peer.send({ type: 'event', envelope: { session_id: session.id, depth: 0, event: { kind, data } } });
    }
  }
  function persist(session, event) {
    session.events.push({ ...event, seq: session.events.length });
  }
  const server = createServer(async (req, res) => {
    const { pathname } = new URL(req.url, 'http://fixture');
    res.setHeader('Cache-Control', 'no-store');
    res.setHeader('Content-Security-Policy', "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; frame-src 'none'");
    function json(body) {
      res.setHeader('Content-Type', 'application/json');
      res.end(JSON.stringify(body));
    }
    function status(code) { res.writeHead(code).end(); }
    if (pathname.startsWith('/api/')) {
      requests.push(`${req.method} ${pathname}`);
      if (await handleApi({ req, pathname, json, status })) return;
      if (pathname === '/api/workspace') {
        res.setHeader('X-Workspace-Key', 'fixture');
        if (req.method === 'GET') return status(204);
        if (req.method === 'PUT') { req.resume(); return status(204); }
      }
      if (req.method === 'GET') {
        switch (pathname) {
          case '/api/settings': return json({ focus: false, juice: 'off' });
          case '/api/host': return json({ workspace: '~/code/fixture', branch: 'main', version: 'v0.0.0-fixture' });
          case '/api/llm': return json({ key_set: true, providers: [] });
          case '/api/models': return json({ models: [model], current: model.id });
          case '/api/commands': return json({ commands: [] });
          case '/api/activity': return json({ standing: [], runs: [] });
          case '/api/index': return json({ status: 'disabled' });
          case '/api/evidence': return json({ status: 'not checked' });
          case '/api/sessions': return json({ sessions: [...sessions.values()].filter((s) => s.title).map(({ id, title, updated_at }) => ({ id, title, updated_at })) });
        }
        const [, id, endpoint] = pathname.match(/^\/api\/sessions\/([^/]+)\/(events|children|mission)$/) ?? [];
        const session = sessions.get(id);
        if (session) {
          if (endpoint === 'events') return json({ events: session.events, session: { model: model.id } });
          if (endpoint === 'children') return json({ children: [] });
          if (endpoint === 'mission') return status(404);
        }
      }
      errors.push(`Unexpected request: ${req.method} ${pathname}`);
      return status(404);
    }
    try {
      const file = join(root, pathname === '/' ? 'index.html' : pathname);
      const data = await readFile(file);
      res.setHeader('Content-Type', mime[extname(file)] ?? 'application/octet-stream');
      res.end(data);
    } catch { status(404); }
  });
  server.on('connection', (socket) => {
    sockets.add(socket);
    socket.on('close', () => sockets.delete(socket));
  });
  server.on('upgrade', (req, socket, head) => {
    if (req.url !== '/api/ws') { errors.push(`Unexpected upgrade: ${req.url}`); socket.destroy(); return; }
    const peer = {};
    peers.add(peer);
    socket.on('close', () => peers.delete(peer));
    websocket(req, socket, head, (frame, send) => {
      frames.push({ session: frame.type === 'open' ? frame.session_id : peer.session?.id, frame });
      switch (frame.type) {
        case 'open': {
          let session = sessions.get(frame.session_id);
          if (!frame.session_id) {
            session = { id: `session-${++nextId}`, events: [], active: false };
            sessions.set(session.id, session);
          }
          if (!session) throw new Error(`Unknown session ${frame.session_id}`);
          peer.session = session;
          peer.send = send;
          send({ type: 'opened', session_id: session.id });
          break;
        }
        case 'intent': {
          const { kind, data } = frame.intent;
          const s = peer.session;
          if (!s) throw new Error('Unbound intent');
          if (kind === 'prompt' && !s.active && !s.title) {
            Object.assign(s, { active: true, title: data.text, updated_at: Date.now(), text: 'Stream before close' });
            persist(s, { type: 'user', text: data.text });
            persist(s, { type: 'turn_state', state: 'running' });
            emit(s, 'message_delta', { text: s.text });
            emit(s, 'approval_request', { request_id: approval.request_id, call, reason: 'Fixture requests approval' });
          } else if (kind === 'approval_response' && s.active && !s.approved && data.request_id === approval.request_id && data.approved === true) {
            s.approved = true;
            persist(s, { type: 'assistant', text: s.text, tool_calls: [call] });
            persist(s, { type: 'tool_result', call_id: call.ID, content: 'Fixture tool result' });
            s.text = '';
            emit(s, 'tool_started', { call });
            emit(s, 'tool_finished', { result: { CallID: call.ID, Content: 'Fixture tool result', IsError: false } });
          } else throw new Error(`Unexpected intent: ${JSON.stringify(frame)} (${s.id})`);
          break;
        }
        default: throw new Error(`Unexpected frame: ${JSON.stringify(frame)}`);
      }
    }, errors);
  });
  await new Promise((resolve, reject) => server.listen(0, '127.0.0.1', resolve).once('error', reject));
  return {
    origin: `http://127.0.0.1:${server.address().port}`, sessions, frames, requests, errors,
    subscribers: (s) => [...peers].filter((peer) => peer.session === s).length,
    notice(s, text) {
      for (const peer of peers) if (peer.session === s) peer.send({ type: 'notice', session: s.id, text });
    },
    background(s, id) {
      emit(s, 'tool_started', { call: { ID: id, Name: 'bash', Args: { command: 'check' } } });
      emit(s, 'tool_finished', { result: { CallID: id, Content: `Running in the background as job ${id} (pid 42)` } });
    },
    delta(s, text) { s.text += text; emit(s, 'message_delta', { text }); },
    finish(s) {
      if (!s.active || !s.approved) throw new Error('Fixture turn is not running after approval');
      s.active = false;
      // The host replays one turn_state row per run: the finished turn's last state.
      s.events = s.events.filter((e) => !(e.type === 'turn_state' && e.state === 'running')).map((e, seq) => ({ ...e, seq }));
      persist(s, { type: 'assistant', text: s.text });
      persist(s, { type: 'turn_state', state: 'complete' });
      emit(s, 'turn_complete', { final_response: s.text, stop_reason: 'answered', usage: { PromptTokens: 10, CompletionTokens: 10, TotalTokens: 20 } });
    },
    close() { for (const socket of sockets) socket.destroy(); return new Promise((resolve) => server.close(resolve)); },
  };
}
