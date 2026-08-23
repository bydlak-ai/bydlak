import { normalizeTag } from "./normalize";

export function tagCounts(tags: readonly string[]): [string, number][] {
  const counts = new Map<string, number>();
  for (const tag of tags) {
    const key = normalizeTag(tag);
    if (key !== "") counts.set(key, (counts.get(key) ?? 0) + 1);
  }
  return [...counts.keys()].sort().map(key => [key, counts.get(key)!]);
}
