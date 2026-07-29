# Global usage

`bydlak usage` prints a JSON array with one lifetime summary. Run it from any checkout; it reads `~/.config/bydlak/usage.sqlite`, not the session database. It starts empty. This storage/CLI slice does not record live requests or import transcripts.

```
bydlak usage --from 2026-12-01 --to 2026-12-31 --by repo
bydlak usage --repo project-a --by endpoint
bydlak usage --endpoint local --by model
```

Dates are inclusive UTC calendar dates; either bound may be omitted. `--repo`, `--endpoint` and `--model` match identifiers exactly and may be combined. `--by` takes `all` (default), `repo`, `endpoint` or `model`. Grouped results contain only matching groups, sorted by identifier.

`Attempts` counts unique attempts; `MissingUsage` counts those without token data. `Input` and `Output` sum known counts; add only these two for known token volume. `CacheRead`, `CacheWrite` and `Reasoning` are inclusive breakdowns, **not additional tokens**. Optional sums cover only attempts reporting that field; null means none reported it. `EstimatedMicroUSD` is a partial estimate in millionths of a US dollar, not an invoice. `UnknownCost` counts attempts excluded from that estimate.

## Capture contract

Open `usageledger.Open(piwire.AgentConfigDir())` once and `Close` it on shutdown. Call `Record(ctx, Event)` with an opaque globally unique attempt ID, original attempt time and safe stable repo/model/endpoint identifiers. Never use raw request data, credentials, remote URLs or transcripts as identifiers. Hash a canonical checkout path if a private, collision-resistant repo ID is needed. Distinct known billed retries and delegate attempts need distinct IDs. Re-delivery must use the original ID: first insert returns `(true, nil)`, a duplicate `(false, nil)` without updating the row. Supply normalized inclusive input/output totals; leave `Usage`, unsupported breakdowns, and unpriced `EstimatedMicroUSD` nil rather than guessing zero. `Report(ctx, Query)` returns the same rows consumed by the CLI.
