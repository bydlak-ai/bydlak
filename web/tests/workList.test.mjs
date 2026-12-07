import assert from 'node:assert/strict';
import { test } from 'node:test';
import { replayToItems, threadBlocks, workSummary } from '../src/lib/transcript.ts';

const call = (ID, Name, Args = {}) => ({ ID, Name, Args });
const result = (call_id, content = 'ok', is_error = false) => ({ type: 'tool_result', seq: 0, call_id, content, is_error });

test('consecutive tool calls across text-less assistant events fold into one work block', () => {
  const names = ['ls', 'read', 'bash', 'read', 'bash', 'read', 'read', 'read', 'read', 'ls'];
  const events = [
    { type: 'user', seq: 0, text: 'what is in this repo?' },
    { type: 'assistant', seq: 1, text: 'I will look around.', tool_calls: names.slice(0, 3).map((n, i) => call(`c${i}`, n)) },
    ...names.slice(0, 3).map((_, i) => result(`c${i}`)),
    ...names.slice(3).flatMap((n, j) => [
      { type: 'assistant', seq: 2, tool_calls: [call(`c${j + 3}`, n)] },
      result(`c${j + 3}`),
    ]),
    { type: 'assistant', seq: 3, text: 'This is Bydlak.' },
  ];
  const items = replayToItems(events);
  const blocks = threadBlocks(items.slice(1));
  assert.deepEqual(blocks.map((b) => b.kind), ['item', 'work', 'item']);
  assert.equal(blocks[1].steps.length, 10);
  assert.equal(workSummary(blocks[1].steps), '2 lists · 6 reads · 2 commands');
});

test('prose between calls starts a new work block', () => {
  const items = replayToItems([
    { type: 'assistant', seq: 0, text: 'first', tool_calls: [call('a', 'read')] },
    result('a'),
    { type: 'assistant', seq: 1, text: 'second', tool_calls: [call('b', 'grep'), call('c', 'grep')] },
    result('b'), result('c'),
  ]);
  const blocks = threadBlocks(items);
  assert.deepEqual(blocks.map((b) => b.kind), ['item', 'work', 'item', 'work']);
  assert.equal(workSummary(blocks[3].steps), '2 searches');
});

test('calls that need attention or have their own card stay out of the fold', () => {
  const items = replayToItems([
    { type: 'assistant', seq: 0, tool_calls: [
      call('a', 'read'),
      call('b', 'read'),
      call('c', 'ask'),
      call('d', 'edit', { path: 'x.go' }),
      call('e', 'bash', { command: 'make' }),
      call('f', 'delegate'),
      call('g', 'read'),
    ] },
    result('a'),
    result('b', 'no such file', true),
    result('e', 'Command is running in the background as job j1 (pid 42).'),
  ]);
  const blocks = threadBlocks(items);
  assert.deepEqual(
    blocks.map((b) => b.kind === 'work' ? `work:${b.steps.map((s) => s.call.ID).join('')}` : b.item.call.ID),
    ['work:a', 'b', 'c', 'd', 'e', 'f', 'work:g'],
  );
});

test('unknown tools are counted by name and a lone step reads singular', () => {
  const tool = (id, Name) => ({ kind: 'tool', id, call: call(String(id), Name) });
  assert.equal(workSummary([tool(1, 'ls')]), '1 list');
  assert.equal(workSummary([tool(1, 'frobnicate'), tool(2, 'frobnicate'), tool(3, 'bash')]), '2 frobnicate · 1 command');
});

test('reasoning between steps folds in, but reasoning alone stays visible', () => {
  const thinking = (id) => ({ kind: 'thinking', id, text: 'hmm', streaming: false });
  const tool = (id) => ({ kind: 'tool', id, call: call(String(id), 'read') });
  assert.deepEqual(threadBlocks([thinking(1), tool(2), thinking(3), tool(4)]).map((b) => [b.kind, b.items?.length]), [['work', 4]]);
  assert.deepEqual(threadBlocks([thinking(1)]).map((b) => b.kind), ['item']);
});
