# [bydlak](https://bydlak.dev/)

[![A European bison in a forest at dusk](docs/hero.jpg)](https://bydlak.dev/)

Bydlak is a local coding harness for your browser and terminal. Run it in a checkout, open the workspace in your browser, and connect your own model. Sessions and the code index stay on your machine; your chosen model endpoint handles inference.

[Website](https://bydlak.dev/) · [Get started](#get-started) · [Releases](https://github.com/bydlak-ai/bydlak/releases) · [Security](docs/security.md)

## What you can do

- **Work with your code in context.** Use `@` to bring files into a prompt, or attach images and PDFs. Inspect a checkout without writes, approve changes as you go, or let the agent run a plan.
- **Give the agent a workflow.** Use bundled [Compound Engineering skills](docs/compound-engineering.md) for planning and review, define slash commands in Markdown, and hand independent tasks to parallel sub-agents.
- **Run where your code lives.** Open the browser workspace on your laptop, forward it from a dev box over SSH, or pipe a task into the headless CLI. Connect MCP tools or expose Bydlak’s code search to another agent.

## Local code search

Search by meaning, keyword, or symbol. The index is built and queried on your machine.

```sh
bydlak search "where do we retry failed requests?"
```

![Held-out code search results (top-10 recall, ~2k-token recall, median query): Bydlak 97.1%, 99.0%, 2.2 ms; Semble 98.0%, 98.0%, 4.5 ms; ColGREP 99.0%, 74.5%, 193.2 ms; ripgrep terms 85.3%, 31.4%, 10.1 ms; ripgrep literal 17.6%, 5.9%, 9.5 ms.](docs/search.svg)

<sub>[Same 51 held-out Semble queries across 10 repositories](benchmark/codeintel/README.md#held-out-search-comparison), run on an Apple M1 Max. Top-10 recall measures what the first 10 results find; budgeted recall measures what fits into roughly 2,000 tokens of context. Query times exclude index building but include process startup for ColGREP and ripgrep; Bydlak and Semble were queried in-process.</sub>

## Get started

Bydlak ships as a single binary for macOS and Linux (arm64 and amd64). See the [setup guide](docs/getting-started.md) to install it.

**You don’t need an environment variable to open the browser workspace.** Run `bydlak` in your project, open the printed URL, then go to **Settings → Providers**. Pick a provider, enter the API key you got from that provider, and choose a model. Until you configure a provider, Bydlak uses a demo model that won’t call a real API.

### Set up from the terminal

Pick **one** row. Replace `YOUR_KEY` with your provider’s key. OpenRouter is an option, not a requirement.

| Provider | Run Bydlak with |
| --- | --- |
| OpenRouter | `BYDLAK_OPENROUTER_API_KEY=YOUR_KEY bydlak` |
| OpenAI | `BYDLAK_PROVIDER=openai BYDLAK_OPENAI_API_KEY=YOUR_KEY bydlak` |
| Anthropic | `BYDLAK_PROVIDER=anthropic BYDLAK_ANTHROPIC_API_KEY=YOUR_KEY bydlak` |
| Google Gemini | `BYDLAK_PROVIDER=google BYDLAK_GOOGLE_API_KEY=YOUR_KEY bydlak` |

Use `BYDLAK_MODEL` to pick a specific model. To connect a custom OpenAI-compatible endpoint, set `BYDLAK_OPENAI_BASE_URL` to its API URL (including `/v1` where required) and use the OpenAI row with the endpoint’s key. For `bydlak inspect`, set provider credentials in the environment: that command doesn’t read keys saved in the browser settings.

See the [environment variable reference](docs/environment.md) for all provider, model, and runtime options.

## The browser workspace

<a href="docs/screenshots/landing.png" target="_blank" rel="noopener noreferrer"><img src="docs/screenshots/landing.png" alt="New session page"></a><br>
<sub>Chat · New session page</sub>

<a href="docs/screenshots/chat.webp" target="_blank" rel="noopener noreferrer"><img src="docs/screenshots/chat.webp" alt="Bydlak chat displaying the held-out search benchmark results"></a><br>
<sub>Chat · Search benchmark results</sub>

<a href="docs/screenshots/files.webp" target="_blank" rel="noopener noreferrer"><img src="docs/screenshots/files.webp" alt="Project file tree beside a syntax-highlighted TypeScript file"></a><br>
<sub>Editor · Browsing TypeScript files</sub>

<a href="docs/screenshots/terminal.webp" target="_blank" rel="noopener noreferrer"><img src="docs/screenshots/terminal.webp" alt="Built-in terminal showing Bydlak’s Git history beside the benchmark conversation"></a><br>
<sub>Terminal · Recent commits</sub>

<a href="docs/screenshots/appearance.webp" target="_blank" rel="noopener noreferrer"><img src="docs/screenshots/appearance.webp" alt="Appearance settings showing the built-in theme previews with Moss selected"></a><br>
<sub>Appearance · Moss theme</sub>
