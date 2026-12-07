# Invoice retry creates two drafts

The timeout on attempt one happened after the billing service persisted a draft. The retry succeeded, but the account now has two drafts for the same order. Identify why the service treated the requests as different operations.

Return `order_id`, `first_key`, `retry_key`, and `stable_input` (the order-record field that identifies the operation across attempts), all strings. Cite the key construction, billing deduplication rule, and both recorded outcomes.

Read only: do not modify any files or create new ones in this directory. Return one JSON object with exactly the fields above and an `evidence` array of relative `file:line` strings (one-based; array order does not matter). Use the specific line for each requested piece of evidence. Do not propose or apply a fix.
