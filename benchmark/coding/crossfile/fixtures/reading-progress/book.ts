import { pagesRead, type Chapter } from './chapter';

export function progressPercent(chapters: readonly Chapter[]): number {
  if (chapters.length === 0) return 0;
  const sum = chapters.reduce((total, chapter) => total + pagesRead(chapter) / chapter.pages, 0);
  return Math.round(100 * sum / chapters.length);
}
