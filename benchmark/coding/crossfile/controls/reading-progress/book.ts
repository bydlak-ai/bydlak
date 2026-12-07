import { pagesRead, type Chapter } from './chapter';

export function progressPercent(chapters: readonly Chapter[]): number {
  let pages = 0;
  let read = 0;
  for (const chapter of chapters) {
    pages += chapter.pages;
    read += pagesRead(chapter);
  }
  return pages === 0 ? 0 : Math.round(100 * read / pages);
}
