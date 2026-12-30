# Getting started

Download the archive for your platform from [GitHub Releases](https://github.com/bydlak-ai/bydlak/releases), verify it against the release's `checksums.txt`, and extract `bydlak` into a directory on your `PATH`.

- `bydlak update` installs the latest stable release from GitHub, even inside a Bydlak source checkout.
- `bydlak upgrade` rebuilds from the current checkout if you run it in the Bydlak source tree. Elsewhere it acts like `update`. Use `bydlak upgrade --from <path-or-url>` to install a specific prebuilt binary instead.

Neither command pushes or publishes anything. A running instance switches binaries when it next becomes idle.

To build from source, use the Go version in `go.mod` and the Node version in `web/.nvmrc`, then run `make install`. With `cargo` on your `PATH`, `make install` also builds the code intelligence engine; without it, Bydlak installs with code search off.

Run `bydlak` in your project, open the printed URL, then add a model provider and API key under **Settings → Providers**. No Bydlak account is required. For terminal setup, see the [provider examples](../README.md#set-up-from-the-terminal) and [environment variable reference](environment.md). See [Security](security.md) before opening an unfamiliar checkout.

## Code search

Inside a git repository, Bydlak indexes the code in the background and gives the agent `search_code`, `outline` and `find_symbol`. The index is built on your machine by an engine shipped inside the binary and stored in your user cache. `bydlak search <query>` searches from the terminal, `bydlak index status` shows the index state, and `bydlak mcp` serves the same search to other coding agents over MCP. Agent-ignore files such as `.agentignore` and `.cursorignore` keep paths out of the index and out of Bydlak's own tools, but not out of shell commands. See [Code intelligence](code-intelligence.md) for settings, ignore files, MCP setup and building with the engine.

With automatic help enabled, a direct request such as `Fix the parser` can include up to three relevant code excerpts in the model's first request. Bydlak waits at most 350 ms for a ready index and skips snippets it cannot verify against the workspace. Add `no initial evidence` to skip this lookup for one turn, or set `code_intel.auto_assist` to `false` to disable automatic help.

## Skills and files

Builds from `main` include [Compound Engineering skills](compound-engineering.md) by default in every project. Type `/` anywhere after a space to choose a skill, for example `Please /ce-code-review this diff`. Prompt templates still run at the start of the message. Existing user, project, and managed skills override bundled skills of the same name.

Type `@` to browse the workspace. Use the arrow keys and Tab to descend into folders or add files, or type `Compare @main.go with @"old version.go"`. Bydlak includes text from those files for this turn only (up to 16 KiB per file, about 64 KiB total). Agent-ignore rules apply. Long prompts fold to a one-line preview; click to expand or collapse.
