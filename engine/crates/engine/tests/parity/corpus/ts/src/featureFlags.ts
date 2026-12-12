export interface Flag {
  name: string;
  enabled: boolean;
  /** Share of users who see the flag, 0 to 100. */
  rolloutPercent: number;
}

/** A stable bucket from 0 to 99 for a user and flag, so rollouts do not flicker. */
function bucket(userId: string, flag: string): number {
  let h = 2166136261;
  for (const ch of `${flag}:${userId}`) {
    h ^= ch.charCodeAt(0);
    h = Math.imul(h, 16777619);
  }
  return Math.abs(h) % 100;
}

/** isEnabled reports whether a flag is on for a user, honouring its rollout percentage. */
export function isEnabled(flags: Flag[], name: string, userId: string): boolean {
  const flag = flags.find((f) => f.name === name);
  if (!flag || !flag.enabled) return false;
  return bucket(userId, name) < flag.rolloutPercent;
}
