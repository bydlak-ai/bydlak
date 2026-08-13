import assert from 'node:assert/strict';
import { test } from 'node:test';
import { chatReducer, initialChatState, replayToItems } from '../src/lib/transcript.ts';

const replay = (events, state = initialChatState) => chatReducer(state, { type: 'replay', items: replayToItems(events) });

const live = (state, kind, data = {}) => chatReducer(state, { type: 'envelope', env: { depth: 0, event: { kind, data } } });

test('step budget is visible with no final prose, live and on replay', () => {
  const active = replay([{type: 'turn_state', seq: 1, state: 'running'}]);
  const done = live(active, 'turn_complete', {stop_reason: 'max_steps', final_response: ''});
  const reopened = replay([{type: 'turn_state', seq: 2, state: 'complete', reason: 'max_steps'}]);
  assert.equal(done.turnActive, false);
  assert.equal(reopened.turnActive, false);
  assert.match(done.items.at(-1).text, /stopped at the step budget/);
  assert.equal(done.items.at(-1).text, reopened.items.at(-1).text);
});

test('reconnect preserves a live approval but clears it if the host was interrupted', () => {
  const pending = live(initialChatState, 'approval_request', {request_id: 'a', call: {ID: 'c', Name: 'write'}});
  const waiting = replay([{type: 'turn_state', seq: 1, state: 'waiting_input'}], pending);
  assert.equal(waiting.pendingApproval.requestId, 'a');
  const interrupted = replay([{type: 'turn_state', seq: 1, state: 'interrupted', reason: 'shutdown'}], waiting);
  assert.equal(interrupted.pendingApproval, null);
  assert.equal(interrupted.turnActive, false);
  assert.match(interrupted.items.at(-1).text, /Check any prior tool or job effects/);
});

test('incomplete tool composition settles on provider error without a result', () => {
  const composing = live(initialChatState, 'tool_progress', {call_id: 'c', name: 'write', bytes: 1});
  const failed = live(composing, 'error', {category: 'provider', error: 'unexpected EOF', retryable: false});
  assert.equal(failed.turnActive, false);
  assert.equal(failed.items[0].interrupted, true);
  assert.equal(failed.items[0].composing, undefined);
  assert.equal(failed.items[0].result, undefined);
  assert.equal(failed.items.at(-1).retryable, false);
});

test('reconnected waits remain active; a live completion clears the wait notice', () => {
  for (const state of ['waiting_job', 'waiting_input', 'running']) {
    const waiting = replay([{ type: 'turn_state', seq: 1, state }]);
    assert.equal(waiting.turnActive, true);
    const done = chatReducer(waiting, { type: 'envelope', env: { depth: 0, event: { kind: 'turn_complete', data: { stop_reason: 'answered' } } } });
    assert.equal(done.turnActive, false);
    assert.ok(!done.items.some(it => it.liveTurn));
  }
});

test('missing outcome after restart settles the dangling tool without inventing a result', () => {
  const state = replay([
    { type: 'user', seq: 0, text: 'go' },
    { type: 'assistant', seq: 1, tool_calls: [{ID: 'c', Name: 'bash'}] },
    { type: 'turn_state', seq: 2, state: 'crash', reason: 'running' },
  ]);
  assert.equal(state.turnActive, false);
  assert.equal(state.items[1].interrupted, true);
  assert.equal(state.items[1].result, undefined);
  assert.match(state.items[2].text, /without a recorded outcome/);
});
