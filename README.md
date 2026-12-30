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

![Median search time and recall within about 2,000 tokens: Bydlak 1.9 ms and 99%, Semble 4.8 ms and 98%, ripgrep terms 11.5 ms and 31.4%, ripgrep literal 10.4 ms and 5.9%.](docs/search.svg)

[51 held-out queries across 10 repositories](benchmark/codeintel/README.md). Bydlak and Semble used warm indexes; ripgrep searched without an index. The chart measures query time, not index build time.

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
