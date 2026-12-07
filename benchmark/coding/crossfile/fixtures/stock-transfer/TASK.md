# Plan transfers from unreserved stock

Change `stock.ts` and `transfer.ts` without changing their exported signatures.
Available stock is on-hand stock minus reservations, clamped to zero.
Use bins in input order (shelf priority), skipping the destination and any
bins with nothing available. Return positive allocations up to the requested
quantity; return the allocations that are possible if stock is short. A zero
request returns no allocations. Quantities are non-negative integers and bin
IDs are unique.
