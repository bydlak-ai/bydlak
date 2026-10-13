import assert from 'node:assert/strict';
import { test } from 'node:test';
import { activity, plan, skills } from './fixtures/project-234.mjs';
import { conditionMet, conditionOutput, groupActivityRuns, runState } from '../src/lib/activity.ts';
import { describeSkill, filterSkills } from '../src/lib/skills.ts';

test('groups actual runs by owning chat and node, not by nearby update times', () => {
  const groups = groupActivityRuns([...activity.runs, { ...activity.runs[0], id: 'foreign', chat: 'other-owner' }]);
  assert.deepEqual(groups.map(g => g.map(r => r.id)), [
    ['current', 'failed', 'idle'], ['ended'], ['delegate'], ['foreign'],
  ]);
});

test('run state comes from activity and exact session attempts, not the owner or timestamp', () => {
  const [current, failed, idle, stale] = activity.runs;
  const node = plan.nodes[0];
  assert.equal(runState(current, node), 'Running');
  assert.equal(runState(failed, node), 'Failed');
  assert.equal(runState(idle, node), 'Idle');
  assert.equal(runState(stale, node), 'Stale');
  assert.equal(runState({ ...current, stale: true }, node), 'Stale');
  assert.equal(runState(failed, { ...node, node: 21 }), 'Idle');
  assert.equal(runState(idle, { ...node, attempts: [{ ...node.attempts[0], session: idle.id }] }), 'Condition met');
  const met = { ...node.attempts[0], session: idle.id, outcome: 'condition met: ready' };
  assert.equal(runState(idle, { ...node, attempts: [met] }), 'Condition met');
});

test('a met condition reads the same before and after the rename from "condition held"', () => {
  for (const prefix of ['condition met', 'condition held']) {
    assert.equal(conditionMet(prefix), true);
    assert.equal(conditionMet(`${prefix}: gate output`), true);
    assert.equal(conditionOutput(`${prefix}: gate output`), 'gate output');
    assert.equal(conditionOutput(prefix), '');
  }
  assert.equal(conditionMet('condition metadata'), false);
  assert.equal(conditionMet('verified by tests'), false);
});

test('catalog filters by supplied scope and description and preserves section text', () => {
  assert.deepEqual(filterSkills(skills, ' REVIEW ', 'local'), [skills[1]]);
  assert.deepEqual(filterSkills(skills, 'patch', 'global'), [skills[0], skills[2]]);
  assert.deepEqual(describeSkill(skills[0], skills), {
    summary: 'Read v1.2 changes.',
    sections: [
      { label: 'Use it when', text: ['Use when reviewing an easy patch.'] },
      { label: 'Not for', text: ['Not for shipping.'] },
      { label: 'Limits', text: ['Needs a diff.'] },
      { label: 'Reach for another skill', text: ['Use ce-ship instead.'] },
    ],
    related: [skills[2]],
  });
});
