import assert from 'node:assert/strict';
import { test } from 'node:test';
import { chatReducer, initialChatState, replayToItems } from '../src/lib/transcript.ts';

const replay = (events) => chatReducer(initialChatState, { type: 'replay', items: replayToItems(events) });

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
