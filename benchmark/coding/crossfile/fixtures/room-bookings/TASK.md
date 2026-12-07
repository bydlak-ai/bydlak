# Allow adjacent room bookings

Change `interval.ts` and `calendar.ts` without changing their exported
signatures. Treat intervals as half-open: touching endpoints don't overlap,
and an interval with end at or before start never overlaps. `canBook` rejects
requests with end at or before start, and only active bookings for the same
room can block a valid request. Room names are compared exactly.
