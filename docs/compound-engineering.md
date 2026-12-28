# Bundled Compound Engineering skills

Bydlak ships the [Compound Engineering skills](https://github.com/EveryInc/compound-engineering-plugin) and makes them available to its coding agent in every project, including delegated checkouts. No install or network connection is needed to load them. For example, ask Bydlak to use `ce-plan` to plan a change or `ce-code-review` to review a diff. The bundle includes the upstream skill files and their supporting references and scripts, not the upstream plugin's host extensions or hooks. Some workflows still need external tools, credentials, or network access when invoked.

Bydlak extracts the snapshot to `<user cache>/bydlak/bundled-skills/compound-engineering-<revision>` (typically under `~/Library/Caches` on macOS and `~/.cache` on Linux). This is a cache, not a place to edit skills. Bydlak doesn't run install hooks or scripts during extraction. To override a skill, use the same frontmatter `name` in `~/.config/bydlak/skills` or `.bydlak/skills`; existing managed installs also take precedence. From highest to lowest priority: checkout-managed, global-managed, user files, project files, bundle. The upstream `disable-model-invocation` flag still keeps manual-only skills out of the model's automatic skill index.

## Refreshing the bundle

The checked-in snapshot lives in `internal/agent/pi/_bundled/compound-engineering`. `REVISION` records the exact upstream commit, `EXECUTABLES` records the Git executable bits that Go's embed filesystem doesn't retain, and `LICENSE` is the unmodified upstream MIT license. Go builds and release installs use this snapshot; Bydlak never pulls updates for it at startup.

- Run `scripts/refresh-compound-engineering.sh` to refresh from upstream `main`, or pass a full upstream commit SHA to pin a specific revision. The script requires Git, tar, and rsync.
- Run `scripts/refresh-compound-engineering.sh --check` to compare the checked-in snapshot with the recorded upstream commit. This check uses the network; regular builds and tests do not fetch the snapshot.
- The **Refresh Compound Engineering skills** GitHub Actions workflow runs weekly or on demand. It tests the candidate and opens or updates a review PR; it does not merge or publish a release. The repository must allow GitHub Actions to create pull requests. If GitHub doesn't run normal PR CI for the workflow token, run the usual checks before merging. Review changes to skill instructions, scripts, and licensing like any other dependency update.
