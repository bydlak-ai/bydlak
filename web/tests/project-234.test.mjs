import assert from 'node:assert/strict';
import { test } from 'node:test';
import { activity, plan, skills } from './fixtures/project-234.mjs';
import {
  conditionMet, conditionOutput, groupActivityRuns, nodeStatus, planCounts, planOrder, runState, splitPlanTitle, summarizeRunGroup, timeAgo, watchFacts,
} from '../src/lib/activity.ts';
import { describeSkill, filterSkills, skillFacts } from '../src/lib/skills.ts';

test('groups actual runs by owning chat and node, not by nearby update times', () => {
  const groups = groupActivityRuns([...activity.runs, { ...activity.runs[0], id: 'foreign', chat: 'other-owner' }]);
  assert.deepEqual(groups.map(g => g.map(r => r.id)), [
    ['current', 'failed', 'idle'], ['ended'], ['delegate'], ['foreign'],
  ]);
  const unlisted = [1, 2, 3].map(i => ({ id: `run-${i}`, chat: `sess-run-${i}`, node: 205, kind: 'scheduled', active: false, updated_at: i }));
  const folded = groupActivityRuns([...activity.runs, ...unlisted], chat => chat === 'owner');
  assert.deepEqual(folded.map(g => g.map(r => r.id)), [
    ['current', 'failed', 'idle'], ['ended'], ['delegate'], ['run-1', 'run-2', 'run-3'],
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

test('page fact lines count what exists and say when work last ran', () => {
  const now = 1700000000000 + 12 * 3600e3;
  assert.equal(watchFacts(0, [], now), 'Nothing standing · nothing running');
  assert.equal(watchFacts(2, activity.runs, now), '2 standing · 1 running · last run 12h ago');
  assert.equal(watchFacts(0, activity.runs.slice(1), now), 'Nothing standing · nothing running · last run 12h ago');
  assert.equal(timeAgo(now - 30e3, now), 'just now');
  assert.equal(timeAgo(now - 5 * 60e3, now), '5m ago');
  assert.equal(timeAgo(now - 3 * 86400e3, now), '3d ago');
  assert.equal(skillFacts(skills), '3 skills · 2 global · 1 in this repo');
  assert.equal(skillFacts([skills[0]]), '1 skill · 1 global');
});

test('plans read in tree order with their statuses counted in page words', () => {
  const nodes = [
    { node: 161, parent: 155, seq: 2, status: 'failed' },
    { node: 155, seq: 0, status: 'done' },
    { node: 157, parent: 155, seq: 1, status: 'active' },
    { node: 163, parent: 157, seq: 0, status: 'cancelled' },
    { node: 300, parent: 999, seq: 0, status: 'weird' },
  ];
  assert.deepEqual(planOrder(nodes).map(n => n.node), [155, 157, 163, 161, 300]);
  assert.equal(nodeStatus('active'), 'running');
  assert.equal(nodeStatus('weird'), 'pending');
  assert.deepEqual(planCounts(nodes), [
    { status: 'done', count: 1 }, { status: 'running', count: 1 }, { status: 'failed', count: 1 },
    { status: 'cancelled', count: 1 }, { status: 'pending', count: 1 },
  ]);
  assert.deepEqual(splitPlanTitle('Close gaps per docs/plans/x.md'), { title: 'Close gaps', source: 'per docs/plans/x.md' });
  assert.deepEqual(splitPlanTitle('Close gaps'), { title: 'Close gaps' });
});

test('a run group is named after its owning chat, or its plan when the chat is not listed', () => {
  const now = 1700000000000 + 12 * 3600e3;
  const [owned, ended, delegated] = groupActivityRuns(activity.runs);
  const titles = new Map([['other-owner', 'what have left in our roadmap?']]);
  const planOf = node => node === 7 ? 5 : undefined;
  assert.deepEqual(summarizeRunGroup(owned, titles, planOf, now), {
    title: 'Scheduled runs · plan #5', meta: 'scheduled · 3 runs · 12h ago', state: 'live', updated: 1700000000000,
  });
  assert.deepEqual(summarizeRunGroup(ended, new Map([['owner', 'Owner chat']]), planOf, now),
    { title: 'Owner chat', meta: 'scheduled · step #8 · 1 run · 12h ago', state: 'stale', updated: 1699999999997 });
  assert.equal(summarizeRunGroup(delegated, titles, planOf, now).meta, 'delegated · 1 run · 12h ago');
  assert.equal(summarizeRunGroup(delegated, titles, planOf, now).state, 'idle');
  assert.equal(summarizeRunGroup(delegated, new Map(), planOf, now).title, 'Delegated runs');
});
