# Route digests using canonical topics

Change `topics.ts` and `digest.ts` without changing their exported signatures.
Trim and lowercase topics, and map `incidents` to `incident`. Apply this to
both the requested topic and subscription topics. Blank requests return no
recipients. Skip paused rows and return each matching ID once in first-matching
input order. Compare IDs exactly; an earlier paused or nonmatching row does
not prevent a later matching row for the same ID from being included.
