# Before every push

Before every push, run the underlying build, test, and lint commands from [the CI workflow](.github/workflows/ci.yml) locally against the commit you intend to push. Run the commands directly; you do not need to launch GitHub Actions. This applies to README-only changes and branch pushes, not just pushes to `main`.

Use a clean checkout and the workflow’s pinned toolchains and commands. A successful CLI build alone is not enough: verify the Go build and tests, the engine and engine-enabled CLI, the web bundle, the benchmark self-tests, and lint. Run Linux-only checks on Linux; a skipped test on macOS is not a pass.

If a check fails or cannot be run, stop and report which check blocked the push. If the commit changes, verify the new commit before pushing.
