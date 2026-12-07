import { canonicalTopic } from './topics';

export type Subscription = { id: string; topics: readonly string[]; paused?: boolean };

export function recipients(rows: readonly Subscription[], topic: string): string[] {
  const key = canonicalTopic(topic);
  return rows.filter(row => row.topics.some(value => canonicalTopic(value) === key)).map(row => row.id);
}
