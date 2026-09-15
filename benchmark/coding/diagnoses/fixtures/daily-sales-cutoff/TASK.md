# Daily sales report drops late orders

The March 2 Los Angeles report omits order A81 even though support saw it placed at 19:42 local time. The report uses `bounds` to set the SQL parameters. Reconcile that window with the store's business day.

Return `order_id` (string), `query_end_utc` and `required_end_utc` (strings in `YYYY-MM-DDTHH:MM:SSZ` format). Cite the business time zone, both lines that compute the query window, and the order timestamp.

Read only: do not modify any files or create new ones in this directory. Return one JSON object with exactly the fields above and an `evidence` array of relative `file:line` strings (one-based; array order does not matter). Use the specific line for each requested piece of evidence. Do not propose or apply a fix.
