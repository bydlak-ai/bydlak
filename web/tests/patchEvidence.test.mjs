import assert from 'node:assert/strict';
import { test } from 'node:test';
import { settledDiffLines } from '../src/lib/patchEvidence.ts';
import { chatReducer, initialChatState, replayToItems } from '../src/lib/transcript.ts';

test('settled writes render the recorded before/after rather than the submitted body', () => {
  assert.deepEqual(settledDiffLines('write', {
    overwrite: true,
    diff: ' 1 context\n-2 worktree version\n+2 replacement',
  }, 'unrelated preview'), [
    { kind: 'ctx', text: 'context' },
    { kind: 'del', text: 'worktree version' },
    { kind: 'add', text: 'replacement' },
  ]);
});

test('live and reopened transcripts carry the same overwrite evidence', () => {
  const call = { ID: 'write-1', Name: 'write', Args: { path: 'file.txt', content: 'new' } };
  const details = { overwrite: true, diff: '-1 old\n+1 new' };
  const replayed = replayToItems([
    { type: 'assistant', seq: 1, tool_calls: [call] },
    { type: 'tool_result', seq: 2, call_id: call.ID, details },
  ]);
  const live = (state, kind, data) => chatReducer(state, { type: 'envelope', env: { depth: 0, event: { kind, data } } });
  const started = live(initialChatState, 'tool_started', { call });
  const ended = live(started, 'tool_finished', { result: { CallID: call.ID, Content: '', IsError: false, Details: details } });
  for (const items of [replayed, ended.items]) {
    const result = items.find((item) => item.kind === 'tool').result;
    assert.deepEqual(settledDiffLines('write', result.Details, call.Args.content), [
      { kind: 'del', text: 'old' },
      { kind: 'add', text: 'new' },
    ]);
  }
});

test('only confirmed creation renders as all additions', () => {
  assert.deepEqual(settledDiffLines('write', { overwrite: false }, 'new file\n'), [
    { kind: 'add', text: 'new file' },
  ]);
  for (const [details, text] of [
    [undefined, '(before/after evidence unavailable)'],
    [{ overwrite: true }, '(no content change)'],
    [{ overwrite: true, diff: '(diff omitted: binary content)' }, '(diff omitted: binary content)'],
  ]) {
    assert.deepEqual(settledDiffLines('write', details, 'not a diff'), [{ kind: 'ctx', text }]);
  }
});

test('existing edit diffs still render', () => {
  assert.deepEqual(settledDiffLines('edit', { diff: '-1 old\n+1 new\n  ...' }, ''), [
    { kind: 'del', text: 'old' },
    { kind: 'add', text: 'new' },
    { kind: 'gap', text: '' },
  ]);
});
