# Ignore conformance fixture

This fixture pins how a path is classified by ignore files: `blocked`, `index_only` or `allowed`. The Go policy (`internal/codeintel/policy_test.go`) and the Rust engine's walker both run against it, so the two cannot drift apart (KTD8 in the code intelligence plan, ADR-0043).

## Layout

- `tree/` is the workspace root.
- `expected.json` maps every path under the materialized tree to its class: `{"paths": {"rel/path": "blocked|index_only|allowed"}}`. Paths are slash-separated and relative to the root. A key ending in `/` is a directory. Every file and directory in the tree is listed, and nothing else.

## Materializing the tree

The tree cannot be used in place. A real `.gitignore` here would hide sibling fixture files from this repository's own git. The repository's `.gitignore` also ignores `.env` and `.env.*` everywhere.

So every path component that starts with `dot_` is stored with `dot_` in place of the leading `.`. For example, `dot_gitignore` becomes `.gitignore`, `secrets/dot_env.local` becomes `secrets/.env.local`, and `secrets/dot_aws/credentials` becomes `secrets/.aws/credentials`. A test suite copies `tree/` into a temporary directory, applying that rename, and classifies the copy. `expected.json` uses the real names. The materialized root has no `.git`.

## Semantics pinned

- **Blocking files:** `.agentignore`, `.bydlakignore`, `.cursorignore`, `.geminiignore`, `.codeiumignore`, `.aiignore`, `.sembleignore`.
- **Index-only files:** `.gitignore`, `.bydlakindexignore`, `.cursorindexingignore`. `.gitignore` applies without a `.git` directory.
- **Default index-only paths:** `.env`, `.env.*`, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `id_rsa`, `id_dsa`, `id_ecdsa`, `id_ed25519`, `credentials.json`, `.aws/credentials`, `.netrc`, `*.tfvars`, `*.tfstate` and `*.tfstate.backup`, at any depth. Ignore-file negations do not re-include them.
- **Blocked wins:** a path that is both blocked and index-only is blocked.
- **Syntax and nesting:** gitignore syntax applies, and nested files apply below their directory. Within one file name, the last matching rule wins and a deeper file beats a shallower one.
- **No cross-file negation:** each file name is evaluated on its own, so a negation in `.cursorignore` cannot re-include a path that `.agentignore` excludes (`other/agent-secret.txt`).
- **Excluded directories:** nothing inside an excluded directory can be re-included (`bydlak-secret/keep.txt`, `build/keep.log`), and everything inside one takes the directory's class.
- **Not consulted:** the global git excludes file and `.git/info/exclude`.
