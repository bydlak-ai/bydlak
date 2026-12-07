import assert from 'node:assert/strict';
import { test } from 'node:test';
import { chatReducer, initialChatState, replayToItems, turnEnd } from '../src/lib/transcript.ts';

const live = (state, kind, data = {}) => chatReducer(state, { type: 'envelope', env: { depth: 0, event: { kind, data } } });
const call = (ID, Name = 'read') => ({ ID, Name, Args: {} });

test('a replayed answer ends on one Answered line counting its steps', () => {
  const items = replayToItems([
    { type: 'user', seq: 0, text: 'what is in this repo?' },
    { type: 'assistant', seq: 1, text: 'Looking.', tool_calls: [call('a', 'ls'), call('b')] },
    { type: 'tool_result', seq: 2, call_id: 'a', content: '.' },
    { type: 'tool_result', seq: 3, call_id: 'b', content: 'x' },
    { type: 'assistant', seq: 4, text: 'This is Bydlak.' },
    { type: 'turn_state', seq: 5, state: 'complete' },
  ]).slice(1);
  const { end, marker } = turnEnd(items, true);
  assert.deepEqual(end, { kind: 'answered', steps: 2, answer: 'This is Bydlak.' });
  assert.equal(marker, items.at(-1), 'the "Turn complete" notice is what the line replaces');
});

test('a live answer has no marker, and a running turn has no end yet', () => {
  let s = chatReducer(initialChatState, { type: 'user', text: 'hi' });
  s = live(s, 'message_delta', { text: 'Hello.' });
  assert.equal(turnEnd(s.items.slice(1), false), null);
  s = live(s, 'turn_complete', { stop_reason: 'answered', final_response: 'Hello.' });
  assert.deepEqual(turnEnd(s.items.slice(1), true), { end: { kind: 'answered', steps: 0, answer: 'Hello.' } });
});

test('stops, budgets, failures and restarts each say so', () => {
  let s = chatReducer(initialChatState, { type: 'user', text: 'go' });
  s = live(s, 'tool_started', { call: call('a', 'bash') });
  const stopped = live(s, 'interrupted');
  assert.deepEqual(turnEnd(stopped.items.slice(1), true).end, { kind: 'stopped', steps: 1 });

  const budget = live(s, 'turn_complete', { stop_reason: 'max_steps', final_response: '' });
  assert.deepEqual(turnEnd(budget.items.slice(1), true).end, { kind: 'budget', steps: 1, limit: 'max_steps' });

  const failed = live(s, 'error', { category: 'provider', error: 'provider returned 429 after 3 retries', retryable: true });
  const { end, marker } = turnEnd(failed.items.slice(1), true);
  assert.equal(end.kind, 'failed');
  assert.equal(end.reason, 'provider returned 429 after 3 retries');
  assert.equal(end.error, marker);

  const crash = replayToItems([{ type: 'user', seq: 0, text: 'go' }, { type: 'turn_state', seq: 1, state: 'crash', reason: 'running' }]);
  assert.deepEqual(turnEnd(crash.slice(1), true).end, { kind: 'cut', steps: 0, state: 'crash', reason: 'running' });
});

test('a reopened running turn keeps going: its state row is not an ending', () => {
  const items = replayToItems([
    { type: 'user', seq: 0, text: 'go' },
    { type: 'assistant', seq: 1, tool_calls: [call('a')] },
    { type: 'turn_state', seq: 2, state: 'running' },
  ]).slice(1);
  assert.equal(turnEnd(items, false), null);
});
