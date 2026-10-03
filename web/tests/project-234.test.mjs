import assert from 'node:assert/strict';
import { test } from 'node:test';
import { activity, plan, skills } from './fixtures/project-234.mjs';
import { groupActivityRuns, runState } from '../src/lib/activity.ts';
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
  assert.equal(runState(idle, { ...node, attempts: [{ ...node.attempts[0], session: idle.id }] }), 'Condition held');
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
