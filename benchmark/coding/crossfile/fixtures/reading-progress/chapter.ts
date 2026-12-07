export type Chapter = { pages: number; read: number };

export function pagesRead(chapter: Chapter): number {
  return chapter.read;
}
