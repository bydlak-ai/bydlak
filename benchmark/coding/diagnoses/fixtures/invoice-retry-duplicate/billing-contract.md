# Draft creation
Deduplication is by exact Idempotency-Key within an account, not by order ID.
A repeated key returns the existing draft even after a client timeout.
