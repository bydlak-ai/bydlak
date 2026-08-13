import assert from 'node:assert/strict';
import { test } from 'node:test';
import { contextFraction, contextLabel, liveContext, replayContext } from '../src/lib/contextLabel.ts';
import { chatReducer, initialChatState } from '../src/lib/transcript.ts';

const catalog = [
  { id: 'large', endpoint: 'https://example.test', context_length: 128, context_source: 'configured' },
  { id: 'small', context_length: 64, context_source: 'reported' },
];
const modelFor = (estimate) => catalog.find((model) => model.id === estimate.model);
const ring = (estimate) => contextFraction(modelFor(estimate)?.context_length, estimate.tokens);
const hover = (estimate) => contextLabel(estimate.model, modelFor(estimate), estimate.tokens);
const event = (data, overrides) => ({
  session_id: 'chat', depth: 0, event: { kind: 'context_estimate', data }, ...overrides,
});

test('live estimates shrink after compaction and use the new model window on switch', () => {
  const before = liveContext(event({ model: 'large', projected_context_tokens: 96 }), 'chat');
  const compacted = liveContext(event({ model: 'large', projected_context_tokens: 32 }), 'chat');
  const switched = liveContext(event({ model: 'small', projected_context_tokens: 32 }), 'chat');
  assert.equal(ring(before), 0.75);
  assert.equal(ring(compacted), 0.25);
  assert.equal(ring(switched), 0.5);
  assert.match(hover(compacted), /example.test · Model: large · Catalog window: 128 tokens \(configured\).*Estimated headroom: 96 tokens/);
  assert.match(hover(switched), /Model: small · Catalog window: 64 tokens \(reported\) · Estimated context used: 32 tokens \(50% of window\) · Estimated headroom: 32 tokens/);
});

test('live estimates ignore delegation, other sessions, and billing; omitted count is unknown', () => {
  const data = { model: 'small', projected_context_tokens: 32 };
  assert.equal(liveContext(event(data, { depth: 1 }), 'chat'), undefined);
  assert.equal(liveContext(event(data, { session_id: 'other' }), 'chat'), undefined);
  assert.equal(liveContext(event(null, { event: { kind: 'turn_complete', data: { usage: { TotalTokens: 32 } } } }), 'chat'), undefined);
  const unknown = liveContext(event({ model: 'small', usage: { TotalTokens: 32 } }), 'chat');
  assert.equal(ring(unknown), undefined);
  assert.match(hover(unknown), /Catalog window: 64 tokens \(reported\) · Estimated context used: unknown · Estimated headroom: unknown/);
  assert.equal(liveContext(event({ model: 'small', projected_context_tokens: 0 }), 'chat').tokens, 0);
});

test('replay seeds from session metadata and preserves zero', () => {
  const replay = JSON.parse('{"events":[],"session":{"model":"small","projected_context_tokens":0}}');
  const empty = replayContext(replay.session);
  assert.equal(ring(empty), 0);
  assert.match(hover(empty), /Estimated context used: 0 tokens \(0% of window\) · Estimated headroom: 64 tokens/);
  assert.equal(ring(replayContext({ ...replay.session, projected_context_tokens: 32 })), 0.5);
  const unknown = replayContext({ model: 'small', usage: { TotalTokens: 999 } });
  assert.equal(ring(unknown), undefined);
  assert.equal(unknown.model, 'small');
  assert.equal(replayContext(), undefined);
  assert.equal(replayContext({ projected_context_tokens: 32 }), undefined);
});

test('a catalog window is required for headroom; ring caps when over the window', () => {
  const uncatalogued = { model: 'absent', tokens: 23 };
  assert.equal(ring(uncatalogued), undefined);
  assert.match(hover(uncatalogued), /Catalog window: unknown · Estimated context used: 23 tokens · Estimated headroom: unknown/);
  const overflow = { model: 'small', tokens: 96 };
  assert.equal(ring(overflow), 1);
  assert.match(hover(overflow), /Estimated context used: 96 tokens \(150% of window\) · Estimated headroom: 0 tokens/);
  for (const invalid of [0, -1, NaN, Infinity, null]) assert.equal(contextFraction(invalid, 23), undefined);
  for (const invalid of [-1, NaN, Infinity, null]) assert.equal(contextFraction(64, invalid), undefined);
});

test('context updates neither dismiss the wait banner nor create transcript rows', () => {
  const state = { ...initialChatState, items: [{ kind: 'notice', id: 1, text: 'waiting', liveTurn: true }] };
  for (const depth of [0, 1]) {
    const env = event({ model: 'small', projected_context_tokens: 32 }, { depth });
    assert.equal(chatReducer(state, { type: 'envelope', env }), state);
  }
});
