import { canonicalTopic } from './topics';

export type Subscription = { id: string; topics: readonly string[]; paused?: boolean };

export function recipients(rows: readonly Subscription[], topic: string): string[] {
  const key = canonicalTopic(topic);
  if (!key) return [];
  const ids = new Set<string>();
  for (const row of rows) {
    if (!row.paused && row.topics.some(value => canonicalTopic(value) === key)) ids.add(row.id);
  }
  return [...ids];
}
