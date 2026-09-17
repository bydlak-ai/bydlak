# Calculate page-weighted reading progress

Change `chapter.ts` and `book.ts` without changing their exported signatures.
Clamp a chapter's read count to the range from zero to its page count. A book's
progress is total clamped pages read divided by total pages, as a percentage
rounded to the nearest integer (half up). Return zero for a zero-page book,
including an empty chapter list. Chapter lengths are non-negative integers.
