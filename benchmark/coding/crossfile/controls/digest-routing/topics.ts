export function canonicalTopic(value: string): string {
  const topic = value.trim().toLowerCase();
  return topic === 'incidents' ? 'incident' : topic;
}
