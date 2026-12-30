# Environment variables

For browser use, run `bydlak` and configure a provider in **Settings → Providers**. The variables below are optional. For terminal-only setup, see the [provider examples](../README.md#set-up-from-the-terminal).

The CLI also reads simple `KEY=value` lines from `~/.config/bydlak/.env`. Variables already in the process environment take precedence. Keep keys out of project files and version control. Set `BYDLAK_THEME` in the shell before launch; the terminal theme is initialized before the `.env` file is loaded.

## Providers and models

| Variable | What it controls |
| --- | --- |
| `BYDLAK_PROVIDER` | Adapter: `openai`, `anthropic`, or `google`. If unset, Bydlak uses the active provider in Settings when available, otherwise the OpenAI-compatible adapter. Set it explicitly to select a provider for a terminal run. |
| `BYDLAK_OPENROUTER_API_KEY` | OpenRouter key. Used on the OpenAI-compatible path if no OpenAI key is configured; on a fresh setup, this selects OpenRouter’s endpoint. If you previously exported the unprefixed name, rename it in your shell or `.env`. Keys saved in Settings don’t need to change. |
| `BYDLAK_OPENAI_API_KEY` | Key for OpenAI or the configured OpenAI-compatible endpoint. |
| `BYDLAK_ANTHROPIC_API_KEY` | Key for Anthropic. Select `BYDLAK_PROVIDER=anthropic` for terminal setup. |
| `BYDLAK_GOOGLE_API_KEY` | Key for the Google Gemini API. Select `BYDLAK_PROVIDER=google` for terminal setup. |
| `BYDLAK_OPENAI_BASE_URL` | OpenAI-compatible API base URL. Defaults to `https://api.openai.com/v1` on a fresh OpenAI setup. |
| `BYDLAK_ANTHROPIC_BASE_URL` | Anthropic API base URL. Defaults to `https://api.anthropic.com`. |
| `BYDLAK_GOOGLE_BASE_URL` | Gemini API base URL. Defaults to `https://generativelanguage.googleapis.com`. |
| `BYDLAK_MODEL` | Model ID to use instead of the configured default. Use an ID understood by your endpoint, such as a `provider/model` ID on OpenRouter. |
| `BYDLAK_FALLBACK_MODELS` | Comma-separated model IDs to try in order after transient failures exhaust retries. They must use the same provider and endpoint. |
| `BYDLAK_LLM_RETRIES` | Positive integer overriding the per-model retry budget for transient failures. |
| `BYDLAK_REASONING` | Requested reasoning effort: `off`, `minimal`, `low`, `medium`, or `high`. Unset leaves the provider default. Support varies by model. |
| `BYDLAK_DISTILL_MODEL` | Model for background context compaction and memory distillation. Defaults to the main model. |
| `BYDLAK_IMAGE_MODEL` | Model used for provider-side image generation. |
| `BYDLAK_STT_MODEL` | Model for speech-to-text transcription. |
| `BYDLAK_TTS_MODEL` | Model for text-to-speech. |
| `BYDLAK_TTS_VOICE` | Voice ID for text-to-speech; use one supported by the selected speech model. |
| `BYDLAK_USAGE_RATES` | JSON mapping endpoint IDs to model IDs to estimated USD per million tokens. Rate fields: `input_usd_per_million`, `output_usd_per_million`, and optional `cache_read_usd_per_million` and `cache_write_usd_per_million`. This is for estimates, not provider billing. |

## Workspace and automation

| Variable | What it controls |
| --- | --- |
| `BYDLAK_LOG_LEVEL` | Console log level: `debug`, `info`, `warn` (default), or `error`. |
| `BYDLAK_THEME` | Terminal color scheme: `dark` (default) or `light`. |
| `BYDLAK_BROWSER_HEADFUL` | Any nonempty value shows the agent-controlled browser in a visible window. This does not control the workspace UI in your own browser. |
| `BYDLAK_ENGINE_DIR` | Directory where Bydlak extracts its bundled code search engine. Defaults to `bydlak/engine` under the OS user cache directory. |
| `BYDLAK_MCP_CONFIG` | Inline JSON for MCP server configuration, for example `{"servers":[{"name":"example","command":"my-mcp-server"}]}`. When unset, Bydlak looks for `mcp.json` files. Only run [MCP tools you trust](security.md). |
| `BYDLAK_SKILLS_AUTO_UPDATE` | Set to `false` to skip startup updates for managed skills and keep cached revisions. Default: enabled. |
| `BYDLAK_MISSIONS` | Set to `1` to enable unattended mission execution in the browser host when write-approval mode is off. |
| `BYDLAK_WAKE_TIMEOUT` | Maximum time in seconds for one scheduled turn. Default: six hours. |
| `BYDLAK_SERVE_DRAIN_TIMEOUT` | Positive number of seconds that `bydlak -serve` waits for an in-flight turn after a client disconnects. |
| `BYDLAK_COMPLETION_CHECK` | JSON argument array for an automatic completion check, e.g. `["go","test","./..."]`. Execution requires an explicitly trusted Git root and is still subject to the unattended command policy. |
| `BYDLAK_COMPLETION_TRUSTED_ROOT` | Absolute Git root trusted for automatic completion checks. Set only for a checkout whose code you trust to run. |

## Releases and process settings

| Variable | What it controls |
| --- | --- |
| `BYDLAK_RELEASE_API` | Override the GitHub API base for release metadata. Defaults to `https://api.github.com/repos/bydlak-ai/bydlak`. |
| `BYDLAK_RELEASE_BASE` | Override the base URL for release archive and checksum downloads. Defaults to `https://github.com/bydlak-ai/bydlak/releases/download`. Leave both release settings unset unless you trust the alternate source. |
| `BYDLAK_EXE` | Path to the running server’s executable. Bydlak sets it for child processes. `update` and `upgrade` use this path as the replacement target unless `--to` is specified; normally you do not set it yourself. |

Bydlak also uses standard system settings: `HOME` for its user configuration directory, `PATH` to find commands, `SHELL` for the workspace terminal, and `WAYLAND_DISPLAY` to detect Wayland on Linux. Build and test tooling may read additional variables; they are not required to run an installed binary.
