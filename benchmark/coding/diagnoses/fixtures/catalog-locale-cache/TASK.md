# Catalog returns the previous language

With a warm catalog cache, switching language occasionally returns the product name from another language. The trace starts with an empty cache. Compare the first two requests, which run sequentially for the same product. Determine why the second response is wrong.

Return `sku`, `requested_locale`, `served_locale`, and `cache_key` (the exact key in use), all strings. Cite the key construction, cache lookup, translation loading, and the two requests for that SKU.

Read only: do not modify any files or create new ones in this directory. Return one JSON object with exactly the fields above and an `evidence` array of relative `file:line` strings (one-based; array order does not matter). Use the specific line for each requested piece of evidence. Do not propose or apply a fix.
