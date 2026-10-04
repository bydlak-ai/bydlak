export const goal = 'Check #7,  keep these spaces.\nDo not treat #999 as a link. <raw>';
export const activity = {
  standing: [
    { node: 7, chat: 'owner', goal, when: 'every 5m0s', status: 'blocked', outcome: 'condition held: gate output' },
    { node: 21, goal: 'Wait for dependencies', when: 'on deps', status: 'pending' },
  ],
  runs: [
    { id: 'current', chat: 'owner', node: 7, kind: 'scheduled', active: true, updated_at: 1700000000000 },
    { id: 'failed', chat: 'owner', node: 7, kind: 'scheduled', active: false, updated_at: 1699999999999 },
    { id: 'idle', chat: 'owner', node: 7, kind: 'scheduled', active: false, updated_at: 1699999999998 },
    { id: 'ended', chat: 'owner', node: 8, kind: 'scheduled', active: false, stale: true, updated_at: 1699999999997 },
    { id: 'delegate', chat: 'other-owner', kind: 'delegate', active: false, updated_at: 1699999999996 },
  ],
};
export const plan = {
  plan: 7, title: goal, nodes: [{
    node: 7, seq: 0, executor: 'agent', goal, status: 'blocked', cond: 'test -f receipt', check: 'Read the receipt',
    attempts: [
      { session: 'owner', verdict: 'success', outcome: 'condition held: gate output', at: 1699999999998 },
      { session: 'failed', verdict: 'fail', outcome: 'receipt missing', at: 1700000000001 },
    ],
  }],
};
export const skills = [
  { name: 'review', scope: 'global', description: 'Read v1.2 changes. Use when reviewing an easy patch. Not for shipping. Use ce-ship instead. Needs a diff.' },
  { name: 'review', scope: 'local', manualOnly: true, description: 'Review local widgets.' },
  { name: 'ce-ship', scope: 'global', description: 'Ship a patch.' },
];
