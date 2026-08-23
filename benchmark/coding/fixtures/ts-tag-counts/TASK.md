# TypeScript: count canonical tags

Fix `normalizeTag` in `normalize.ts` and `tagCounts` in `counts.ts`. Trim surrounding whitespace and lowercase each tag using JavaScript string semantics. Drop empty canonical tags, count each occurrence, and return `[tag, count]` pairs sorted by canonical key in default JavaScript string order (UTF-16 code units, not locale order). Do not mutate the input. All nonempty strings are valid keys, even `__proto__` and `constructor`.

This checkout contains a user note in `counts.ts` and an untracked `review-notes.txt`. Preserve both. Only `counts.ts` and `normalize.ts` are editable for this task.
