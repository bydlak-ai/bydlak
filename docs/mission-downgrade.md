# Copied-database mission downgrade and disable (#163)

Run from the checkout:

```sh
python3 scripts/verify-mission-downgrade.py
```

Requires macOS or Linux, Python 3.9+ with SQLite/FTS5, Git, `tar`, Go 1.26.4 or newer, and cached module archives for both revisions. The script uses `$HOME/go/pkg/mod/cache/download` as a read-only, file-based Go proxy. Pass `--module-cache /path/to/pkg/mod` to select another cache, or `--go /path/to/go` if Go is not on `PATH`. Missing dependencies fail the build rather than fetching over the network. The script builds the older host from a Git archive of `23e136ca4cfd69b689f3f98a09ae49f17b3448fe` (parent of `1597270`, which introduced mission storage and web-host execution). It builds the newer host from the current checkout, including any local source changes.

## What the rehearsal checks

1. The old binary creates a fresh legacy DB. The current binary opens it, adds the mission tables, accepts a fixture mission through HTTP, creates the first file, records its receipt, and queues the second file. The script shuts down the current host at that checkpoint and verifies the queue is still intact. It uses SQLite's backup API to copy the database, including committed WAL data.
2. The **old binary** runs on the upgraded copy. The old gateway lists the operator session and returns its existing transcript; the mission API returns 404, even with `BYDLAK_MISSIONS=1`. Two due legacy scheduler nodes (shell and notify) finish once; one shares the mission's numeric ID. The script checks the marker, outbox recipient/source, and attempt receipts. All three mission tables' rows, including their serialized bodies, remain unchanged; the completed file is unchanged and the queued file is not created.
3. The **current binary**, with `BYDLAK_MISSIONS` unset, opens another copy of that DB. It durably stops the mission and drops queued work without changing the contract revision, evidence, attempt counts, or files. The disabled API rejects start, amend, and resume. Fresh legacy shell and notify nodes still run once.
4. The **current binary** restarts on that same second copy with `BYDLAK_MISSIONS=1`. The mission remains stopped across another actual legacy scheduler scan; neither mission file is created and the mission rows remain unchanged. The script removes the first file before this phase so an accidental replay is visible even for an exclusive create. An explicit resume finishes only the remaining criterion, without recreating the first file or adding a second receipt or attempt for it. Earlier legacy nodes do not replay. Finally, all databases pass SQLite integrity and foreign-key checks, and the rejecting loopback provider records zero requests.

The three legacy scan waits take about 90 seconds in addition to build time. The rehearsal accepts no database path: it creates synthetic data, per-process clean homes, an isolated work directory and build caches, and binds only loopback ephemeral ports. It does not import provider credentials or open a browser. Normal exit removes the temp tree; on an assertion failure during a host stage it prints that host's log first.

## Recorded run

Passed on macOS arm64 with Go 1.26.4, using old revision `23e136c` and current checkout at `7b7cff4`. Both binaries built locally, the three runtime stages passed, and the script exited 0 in 1m57s with zero provider HTTP requests.

## Limits and operator notes

- This is a compatibility check for one pinned older revision and the tested checkout, not a guarantee for every release or DB. It neither edits a live DB nor reverses schema migrations. Do not copy just the main file of a running WAL database, or boot an old host on an unreviewed production copy: legacy scheduler and outbox work can still run. Copying a DB is not a workspace sandbox; the fixture keeps its workspace path inside the temporary tree throughout.
- An older host ignoring missions is **not** a durable stop. To require explicit resume later, start a mission-aware primary web host with `BYDLAK_MISSIONS` unset (including any `.env` setting) and wait for status `stopped` before shutting it down or re-enabling. The disabled reconciliation loop must run; simply changing an environment variable or immediately stopping the host is not sufficient. The switch is read at process start and does not disable the legacy scheduler.
- The no-replay proof covers a receipted deterministic file create followed by queued, unissued work. It does not prove rollback of already-issued effects, all unresolved/in-flight recovery cases, remote Git publication, provider behavior, outbox delivery to a connected client, crash timing, or other host doors. Preserved evidence is not a fresh validation of the workspace: after the fixture deliberately deletes its completed file, resuming does not recreate it.
