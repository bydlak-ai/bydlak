# Dispatch poller wakes too frequently

The team configured a thirty-second idle poll delay. The staging trace shows the poller requesting a much shorter delay even though it loaded the expected setting. Trace the value from configuration to the sleep call.

Return `configured_seconds` and `effective_milliseconds` (integers) and `api_unit` (the plural unit name expected by the waiting API). Cite the config value, conversion, sleep call, both timer contract rules, and the first recorded idle sleep.

Read only: do not modify any files or create new ones in this directory. Return one JSON object with exactly the fields above and an `evidence` array of relative `file:line` strings (one-based; array order does not matter). Use the specific line for each requested piece of evidence. Do not propose or apply a fix.
