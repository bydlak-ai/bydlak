# Code intelligence

Bydlak indexes the code in your workspace so the agent can find what a task needs without reading file after file. The index combines structure (functions, types and config blocks parsed with tree-sitter), keyword search (BM25) and meaning (static code embeddings), and ranks the results with code-aware rules ported from [Semble](https://github.com/MinishLab/semble) v0.9.1.

The index is built by a separate program, `bydlak-engine`, written in Rust and shipped inside the `bydlak` binary. On first use Bydlak extracts it into your user cache directory and runs it as a child process. When Bydlak exits, the engine exits too. If the engine crashes, Bydlak restarts it, and the agent keeps working with `grep`, `find` and `read` in the meantime. [ADR-0042](adr/0042-code-intelligence-engine-child-process.md) explains why it is a separate process.

Code intelligence works on macOS and Linux (amd64 and arm64). Queries are tuned and evaluated for English.

## At a glance

1. You open a workspace inside a git repository. Bydlak starts the engine for the repository's root in the background.
2. The engine walks the repository, skips anything ignored or unsuitable (see [What is indexed](#what-is-indexed)), splits files into chunks along their structure, and embeds them. The index is saved to your user cache, so the next start only rechecks changed files.
3. The agent gets three search tools. While indexing runs, they answer from the part already indexed and say how much is covered.
4. Edits the agent makes through Bydlak are reflected in the next search. Edits made outside Bydlak (an editor, a `git checkout` in another terminal) are picked up by a background check every 30 seconds, and the files behind a query's hits are rechecked when the query runs.

The web UI shows the index state in a chip in the workspace. Clicking it opens a panel with the state, files and chunks, languages, last refresh, a search box, and buttons to restart the engine and to rebuild the index.

## Agent tools

| Tool | What it does |
|---|---|
| `search_code` | Searches by meaning and keywords. Returns ranked `path:start-end` ranges with short snippets, within a token budget (default 2000, maximum 8000). Takes a `query`, an optional `path` to limit the search, and an optional `budget`. Says so when nothing matches confidently. |
| `outline` | Lists the functions, types and methods defined in a file or directory, with line ranges. |
| `find_symbol` | Finds where a symbol is defined, by name (for example `Supervisor.Call`). |

Results are wrapped in a `<repository-data>` fence and described to the model as file content, never as instructions. The agent's instructions tell it to use `search_code` first when exploring and `grep` or `find` for exact strings. `grep`, `find` and `read` work as before, apart from agent-ignore files (below) and automatic help.

The tools are registered when the session starts if indexing is on for the workspace and the binary has an engine. If the engine is down later, each call returns a short error that points the agent at `grep`, `find` and `read`, and the turn continues. A delegated child working outside the indexed repository does not get the search tools. `bydlak inspect` includes them.

### Automatic help

When the agent explores with `grep` or `find` instead of searching, Bydlak appends the top search hits to the tool result. A call counts as exploratory when its result is empty or truncated and no `search_code` query in the last three turns shares a word with its pattern. Each attachment holds at most three hits and about 600 tokens, never repeats a hit already shown in the session's context, and is skipped if the engine is not ready or takes longer than 1.5 seconds. The original `grep` or `find` result is never changed. Attachments are marked as automatic in the transcript and counted in exported trajectories.

To turn automatic help off, use the **Automatic help** switch in Settings, under **Code intelligence**, or set `"auto_assist": false` (see [Settings](#settings)). The change applies from the next `grep` or `find` call. The search tools stay available.

## Ignore files

Bydlak reads two kinds of ignore file. All use gitignore syntax, and all nest: a file in a subdirectory applies to that subdirectory.

| Kind | Files | Effect |
|---|---|---|
| Blocking (agent-ignore) | `.agentignore`, `.bydlakignore`, `.cursorignore`, `.geminiignore`, `.codeiumignore`, `.aiignore`, `.sembleignore` | Not indexed, and Bydlak's own tools refuse or skip the path (see the list below). |
| Index-only | `.gitignore`, `.bydlakindexignore`, `.cursorindexingignore` | Not indexed and not in search results. The agent can still read, list, grep and write the path. |
| Default secret patterns (index-only) | `.env`, `.env.*`, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `id_rsa`, `id_dsa`, `id_ecdsa`, `id_ed25519`, `credentials.json`, `.aws/credentials`, `.netrc`, `*.tfvars`, `*.tfstate`, `*.tfstate.backup` | Built in. Never indexed, at any depth. A negation (`!.env`) in an ignore file cannot bring them back. |

A blocked path is refused or skipped by:

- `read`, `write`, `edit`, `show`, and `browser` for `file://` URLs: they refuse with an error such as `secrets/token.txt is excluded by .agentignore (rule "secrets/")`.
- `ls`, `find` and `grep`: they skip blocked entries without comment.
- `undo`: it will not restore a blocked file and says so in its plan.
- `search_code`, `outline` and `find_symbol`, in the agent, `bydlak search`, `bydlak mcp` and the web UI: results are filtered again before anyone sees them.
- The web UI's file routes: blocked files are not listed or served.

Rules:

- **Blocked beats index-only.** If any agent-ignore file excludes a path, it is blocked, whatever the index-only files say.
- **Each file is judged on its own.** For one file name, the files of that name from the workspace root down to the path apply, outermost first, and the last matching rule wins, as in git. A negation in one file cannot re-include a path that a different file excludes: `!secrets/` in `.cursorignore` does not undo `secrets/` in `.agentignore`.
- **A directory's exclusion covers its contents.**
- **Every route to a file gets the same answer.** Paths are resolved to their canonical form first, so relative paths, absolute paths, `../` and symlinks all reach the same decision. For a path outside the workspace, the agent-ignore files from that path up to its own git root apply.
- `.git/info/exclude` and the global git excludes file are not read. `.gitignore` applies even outside a git repository.

Index-only files keep paths out of search, not away from the agent. In particular, the default secret patterns stop `.env` files from being indexed, but the agent can still `read` them. To keep a file away from the agent's tools, list it in `.agentignore` (or another blocking file).

Delegated children and `bydlak mcp` use the same rules. [ADR-0043](adr/0043-agent-ignore-files-confine-bydlak-tools.md) records the decision.

### What ignore files do not confine

Ignore files are a guard against accidents, not a security boundary.

- **Shell commands are not confined.** The `bash` tool can read and change anything your user can, including blocked files and the ignore files themselves. A model that wants a blocked file can `cat` it.
- **Checkpoints still capture blocked files.** Before the agent's first change in a turn, Bydlak snapshots the git working tree (tracked and untracked files, `.gitignore` respected) into git objects under `refs/bydlak/checkpoints/<session>` in your repository. Blocked files that are not in `.gitignore` are included in these snapshots. They stay in your local `.git` directory. The `changes` tool, which compares the working tree with that snapshot, can show the names and change counts of blocked files, but not their contents. `undo` will not restore them.
- **Other programs are not affected**: your editor, other agents, MCP servers you connect to Bydlak, and anything else running as your user.

### Approval for ignore-file edits

The agent cannot create, change or delete an ignore file of either kind, at any depth, through `write`, `edit` or `undo` without your approval. File names are matched without regard to case.

- In the web UI, a `--serve` client, or a terminal run whose standard input is a terminal, Bydlak asks you, as for any other approval.
- Everywhere else the change is denied at once, with a message telling the agent not to retry and to ask you instead. This covers scheduled wakes, `/mission` turns, delegated children, runs with piped or redirected standard input, and any session whose front end has not declared that a person can answer.

Shell commands can still change ignore files (see above).

## When indexing starts

By default Bydlak indexes a workspace when it opens it, but only inside a git repository. The index covers the whole repository from its root (the directory holding `.git`), even if you opened a subdirectory. Outside a git repository nothing is indexed unless you turn it on, because a folder such as your home directory would copy dotfiles and shell history into the cache.

## Settings

The switches live in your Bydlak settings, `~/.config/bydlak/settings.json`, never in the repository.

| Setting | Default | Effect | Where to change it |
|---|---|---|---|
| `enabled` | on | Turns indexing off everywhere. | Settings → Code intelligence → **Code index** |
| `all_folders` | off | Also indexes folders outside git repositories. | `settings.json` only |
| `folders` | none | Turns indexing on or off for one folder (the repository root inside a git repository). | `bydlak index on` / `bydlak index off`, or Settings → **Index this folder** |
| `auto_assist` | on | Automatic help on `grep` and `find`. | Settings → **Automatic help** |

```json
{
  "code_intel": {
    "enabled": true,
    "all_folders": false,
    "auto_assist": true,
    "folders": {
      "3b1f…(sha256 of the folder path)": false
    }
  }
}
```

The keys under `folders` are the hex SHA-256 of the folder's absolute path, so the file does not list your folders. Use `bydlak index on|off` or the UI rather than editing them by hand. A folder switch wins over `all_folders`; the global `enabled: false` wins over everything.

Changes to `enabled`, `all_folders` and `folders` take effect the next time Bydlak starts. The engine restart button does not re-read them. `auto_assist` applies from the next call.

## Command line

```
bydlak search <query> [--json] [--budget N] [--path P] [--wait D]
```

Searches the workspace's code index with the ranking the agent's `search_code` gets and prints its result, or JSON hits with `--json`. It waits up to `--wait` (default 10s) for indexing to finish, then answers with what is indexed. Agent-ignore files apply as they do to the agent. `--budget` is the token budget and `--path` limits the search to a file or directory.

```
bydlak index status [--wait D] | purge [--all] [--force] | on | off
```

- `status` shows the state (`starting`, `indexing`, `ready`, `degraded`, `off` or `failed`), coverage, files and skipped files, chunks, languages, last refresh, skipped secret chunks and the cache directory.
- `purge` deletes this workspace's index cache; `--all` deletes every workspace's. It refuses a cache that a running Bydlak is writing unless you pass `--force`.
- `on` and `off` turn indexing on or off for this folder in your user settings.

```
bydlak mcp [--wait D]
```

Serves `search_code`, `outline` and `find_symbol` for the current directory's code index over MCP on stdio, for other agent harnesses. It is search only: no tool writes or runs commands, and agent-ignore files apply. Calls that arrive within `--wait` (default 10s) of startup wait for indexing to finish; later calls answer at once, with partial results while indexing continues.

All three commands work on the current directory, or on the directory given with the global `--workspace` option (`bydlak --workspace ~/src/app search "retry backoff"`). They start their own engine for the workspace; see [Cache](#cache) for how they share an index with a running Bydlak.

`search`, `index` and `mcp` are commands now. `bydlak search foo` used to send "search foo" to the agent as a prompt. To do that, use `bydlak -q "search foo"`.

## Cache

| What | Where |
|---|---|
| Index | `<user cache>/bydlak/index/<first 16 hex digits of the SHA-256 of the workspace root>/` |
| Extracted engine | `<user cache>/bydlak/engine/<engine version>-<hash>/bydlak-engine`, or under `$BYDLAK_ENGINE_DIR` when set |

The user cache is `~/Library/Caches` on macOS and `$XDG_CACHE_HOME` (default `~/.cache`) on Linux. The engine is never extracted to `/tmp`, which may be mounted `noexec`; set `BYDLAK_ENGINE_DIR` if your cache directory cannot hold executables.

The index caches together are kept under 2 GB. When an engine opens a cache for writing, it deletes caches of workspaces not opened for 30 days, then the least recently opened ones until the total is under the cap, skipping any that another engine is using.

Only one engine writes a workspace's cache at a time: the first takes a lock (`writer.lock`) and keeps it while it runs. A second process for the same workspace, such as `bydlak search` or `bydlak mcp` while the web UI is open, builds its index in memory from the saved cache and never writes it. `bydlak index status` shows `read-write` or `read-only` next to the cache path.

To delete an index, run `bydlak index purge` (or `--all`), or use the rebuild button in the web UI's index panel. With `--force`, purge deletes a cache in use: the running engine keeps serving from memory and rebuilds the cache when it restarts.

## MCP setup for other harnesses

`bydlak mcp` lets other coding agents use Bydlak's search with Bydlak's ignore rules. The harness starts it as a stdio MCP server. It indexes the directory it is started in, so start it from the repository or pass `--workspace`. The formats below match each tool's documentation in December 2026; verify them against your version.

**Claude Code.** From the repository:

```
claude mcp add bydlak-search -- bydlak mcp
```

Add `--scope project` before `--` to write it to `.mcp.json` and share it with the repository, or put this in `.mcp.json` yourself:

```json
{
  "mcpServers": {
    "bydlak-search": {
      "command": "bydlak",
      "args": ["mcp"]
    }
  }
}
```

**Codex.** In `~/.codex/config.toml`:

```toml
[mcp_servers.bydlak-search]
command = "bydlak"
args = ["--workspace", "/path/to/repo", "mcp"]
```

or `codex mcp add bydlak-search -- bydlak mcp`. Codex also accepts a `cwd` key; either it or `--workspace` pins the repository.

**OpenCode.** In `opencode.json` (or `opencode.jsonc`) in the repository:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "bydlak-search": {
        "type": "local",
        "command": ["bydlak", "mcp"]
      }
    }
  }
}
```

Older OpenCode versions put the server directly under `"mcp"` (without `"servers"`) and use `"enabled": true`.

**Pi.** In `.pi/mcp.json` in the repository (read once you trust the project) or `~/.pi/agent/mcp.json`:

```json
{
  "mcpServers": {
    "bydlak-search": {
      "command": "bydlak",
      "args": ["mcp"]
    }
  }
}
```

Pi versions without built-in MCP support need an MCP extension such as `pi-mcp-adapter`, which reads the same file.

## What is indexed

Full support (file outline, symbol lookup, chunks along functions and types):

| Language | Files |
|---|---|
| TypeScript, TSX | `.ts`, `.mts`, `.cts`, `.tsx` |
| JavaScript, JSX | `.js`, `.mjs`, `.cjs`, `.jsx` |
| Python | `.py`, `.pyi` |
| Java | `.java` |
| C++ | `.cc`, `.cpp`, `.cxx`, `.c++`, `.hpp`, `.hh`, `.hxx`, `.h++`, `.h`, `.ipp`, `.tpp` |
| C# | `.cs` |
| Go | `.go` |
| Rust | `.rs` |

Scripts without an extension are recognised by a `python`, `node`, `deno`, `bun`, `ts-node` or `tsx` shebang.

Config and infrastructure files are chunked along their own structure and labelled by key path or block name:

| Format | Files |
|---|---|
| JSON | `.json`, `.jsonc`, `.json5` |
| YAML, including CI workflows | `.yaml`, `.yml` |
| TOML | `.toml` |
| HTML | `.html`, `.htm`, `.xhtml` |
| CSS | `.css` |
| Terraform / HCL | `.tf`, `.hcl` (`.tfvars` is excluded as a secret file) |
| Markdown | `.md`, `.markdown` |
| Dockerfile | `Dockerfile`, `Containerfile`, `Dockerfile.*`, `*.dockerfile` |
| Protocol Buffers | `.proto` |
| GraphQL | `.graphql`, `.graphqls`, `.gql` |
| Makefile | `Makefile`, `GNUmakefile`, `.mk`, `.mak` |
| CMake | `CMakeLists.txt`, `.cmake` |

Every other text file, including C, PHP, Ruby, Kotlin, Swift, shell and SQL, is searchable as plain text in line-based chunks.

Never indexed:

- Paths excluded by ignore files or the default secret patterns (above).
- `.git`, and the dependency directories `node_modules`, `vendor`, `third_party` and `bower_components`.
- Lockfiles: `package-lock.json`, `npm-shrinkwrap.json`, `yarn.lock`, `pnpm-lock.yaml`, `bun.lock`, `bun.lockb`, `deno.lock`, `Cargo.lock`, `go.sum`, `go.work.sum`, `poetry.lock`, `Pipfile.lock`, `uv.lock`, `pdm.lock`, `composer.lock`, `Gemfile.lock`, `mix.lock`, `pubspec.lock`, `Podfile.lock`, `Package.resolved`, `packages.lock.json`, `flake.lock`, `gradle.lockfile`, `conan.lock`, `.terraform.lock.hcl`.
- Files over 1 MB, binary files (a NUL byte in the first 8 KB), and files that are not valid UTF-8.
- Minified files (any line over 5000 characters, or lines averaging over 300).
- Generated files: a `Code generated … DO NOT EDIT`, `@generated` or `<auto-generated` marker in the first 10 lines.
- Chunks that look like secrets: AWS access key IDs, GitHub tokens (`ghp_`, `gho_`, `ghu_`, `ghs_`, `ghr_`, `github_pat_`), `sk-` API keys, PEM private-key headers, and long random-looking tokens (20 or more characters mixing letters and digits, with high entropy). The rest of the file is still indexed. `bydlak index status` reports how many chunks were skipped.

These filters apply to the index only. `read` and `grep` still see such files unless an agent-ignore file blocks them.

## When indexing fails

If indexing keeps failing, Bydlak stops trying and shows the index as `failed`. That happens when the engine crashes five times within five minutes, or when its initial indexing fails three times in a row. The agent keeps working with `grep`, `find` and `read`. **Restart** in the index panel, or a new Bydlak session, tries again.

A failed index comes with a short report: what failed, the engine version and platform, and the engine's last output. Bydlak removes paths, file names and your user, host and folder names from it, but check it before sending. Please [open an issue](https://github.com/bydlak-ai/bydlak/issues/new) and paste the report. The index panel has a **Copy report** button, and `bydlak index status` prints the report.

## Privacy

Code search runs entirely on your machine. Indexing, embedding and search send nothing anywhere: the model weights ship inside the binary, the engine contains no networking code, and CI checks on Linux that it makes no network system calls. The index stays in your user cache.

This does not make a Bydlak session offline. Search results, like anything else the agent reads, go to the model provider you configured as part of the conversation. Ignore files and secret filtering decide what the index and Bydlak's tools see; they do not change what the agent sends for files it is allowed to read.

## Building from source

Release binaries include the engine. A plain `go build` or `go install` does not: it builds without a Rust toolchain, and code intelligence reports `off (built without engine)`.

To build with the engine you need:

- Rust, through `rustup`. `engine/rust-toolchain.toml` pins the version, and the build script adds the target it needs.
- `curl`, to fetch the model weights.

Then:

```
make engine                                   # fetch models, build the engine, pack it for this machine
go build -tags codeintel -o bydlak ./cmd/bydlak
```

`make engine` runs `scripts/fetch-models.sh`, which downloads the two embedding models at the Hugging Face revisions pinned in `engine/models.lock` into `engine/models/` and checks each file's SHA-256. This is the only build step that uses the network, and it does nothing once the files match. It then runs `scripts/build-engine.sh <goos> <goarch>`, which builds `bydlak-engine` and packs it, zstd-compressed, into `internal/codeintel/blob/`. The `codeintel` build tag embeds that directory; a tagged build without it fails to compile.

`make install` does both and installs `bydlak` with the engine when `cargo` is on your `PATH`, and without it (with a warning) otherwise.

Linux engines are static musl binaries, linked with `cargo-zigbuild` when it is installed. macOS engines are ad-hoc signed at build time. See [Testing](10-testing.md#code-intelligence-engine) for the engine's checks.
