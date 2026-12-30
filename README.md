# [bydlak](https://bydlak.dev/)

[![A European bison in a forest at dusk](docs/hero.jpg)](https://bydlak.dev/)

Bydlak is a local coding harness for your browser and terminal. Run it in a checkout, open the workspace in your browser, and connect your own model. Sessions and the code index stay on your machine; your chosen model endpoint handles inference.

[Website](https://bydlak.dev/) · [Get started](#get-started) · [Releases](https://github.com/bydlak-ai/bydlak/releases) · [Security](docs/security.md)

## What you can do

- **Work with your code in context.** Use `@` to bring files into a prompt, or attach images and PDFs. Inspect a checkout without writes, approve changes as you go, or let the agent run a plan.
- **Give the agent a workflow.** Use bundled [Compound Engineering skills](docs/compound-engineering.md) for planning and review, define slash commands in Markdown, and hand independent tasks to parallel sub-agents.
- **Run where your code lives.** Open the browser workspace on your laptop, forward it from a dev box over SSH, or pipe a task into the headless CLI. Connect MCP tools or expose Bydlak’s code search to another agent.

## The browser workspace

Four views from a sample project. Click any screenshot to see it full size, or Ctrl/⌘-click to open it in a new tab on GitHub.

<table>
  <tr>
    <td width="50%" valign="top">
      <a href="docs/screenshots/chat.webp" target="_blank" rel="noopener noreferrer"><img src="docs/screenshots/chat.webp" alt="Bydlak demo chat with session history and a completed directory listing step" width="640"></a><br>
      <strong>Chat and tool activity.</strong> Follow a demo conversation, inspect the agent’s directory-listing step, and switch between sessions from the sidebar.
    </td>
    <td width="50%" valign="top">
      <a href="docs/screenshots/files.webp" target="_blank" rel="noopener noreferrer"><img src="docs/screenshots/files.webp" alt="Project file tree beside a syntax-highlighted TypeScript file" width="640"></a><br>
      <strong>Files and editor.</strong> Browse the project tree and open a source file in the adjacent editor without leaving the workspace.
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <a href="docs/screenshots/terminal.webp" target="_blank" rel="noopener noreferrer"><img src="docs/screenshots/terminal.webp" alt="Built-in terminal showing Git history and tracked files beside the file tree" width="640"></a><br>
      <strong>Integrated terminal.</strong> Run shell commands in the project while keeping the files in view.
    </td>
    <td width="50%" valign="top">
      <a href="docs/screenshots/providers.webp" target="_blank" rel="noopener noreferrer"><img src="docs/screenshots/providers.webp" alt="Provider settings showing the active demo configuration and Add provider control" width="640"></a><br>
      <strong>Provider settings.</strong> See which provider and model are active, and add or switch providers from the browser.
    </td>
  </tr>
</table>

## Local code search

Search by meaning, keyword, or symbol. The index is built and queried on your machine.

```sh
bydlak search "where do we retry failed requests?"
```

| Search | Median query | Recall in top 10 | Recall within ~2k tokens |
| --- | ---: | ---: | ---: |
| Bydlak | **2.2 ms** | 97.1% | **99.0%** |
| Semble 0.9.1 | 4.5 ms | 98.0% | 98.0% |
| ColGREP 1.8.5 | 193.2 ms | **99.0%** | 74.5% |
| ripgrep 15.1.0 (terms) | 10.1 ms | 85.3% | 31.4% |
| ripgrep 15.1.0 (literal) | 9.5 ms | 17.6% | 5.9% |

[Same 51 held-out Semble queries across 10 repositories](benchmark/codeintel/README.md#held-out-search-comparison), run on an Apple M1 Max. Top-10 recall measures what the first 10 results find; budgeted recall measures what fits into roughly 2,000 tokens of context. Query times exclude index building but include process startup for ColGREP and ripgrep; Bydlak and Semble were queried in-process.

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
