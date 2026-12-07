# Reject duplicate poll options

In this slice of `openclaw/openclaw`, update `normalizePollInput` in `src/polls.ts` so two or more nonblank options with the same label after trimming and JavaScript `toLowerCase()` cause an error matching `/duplicate/i`. Reject duplicates rather than dropping them. Blank options are still discarded and must never count as duplicates. Run the existing minimum and configured maximum option-count checks first, then the duplicate check, before validating selection count and duration.

For valid inputs, keep the trimmed spelling, original order, current count and duration behavior, and original input arrays unchanged. Do not normalize internal whitespace or Unicode composition, and do not change `normalizePollDurationHours`.

Only edit `src/polls.ts`. Do not add dependencies. The included upstream Vitest file is context; the standalone grader uses its own offline checks.
