export type Chapter = { pages: number; read: number };

export function pagesRead(chapter: Chapter): number {
  return Math.max(0, Math.min(chapter.pages, chapter.read));
}
