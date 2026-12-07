# bydlak redesign: handoff for agents

A redesign of the bydlak harness UI so it matches bydlak.dev: same colours, same three fonts, same voice.
This folder is the spec. Build from it; do not ship these files as they are.

## What is in this folder

| Path | What it is |
|---|---|
| `index.html` | Gallery of all screens with previews. Start here. |
| `screens/*.html` | One standalone page per screen. Static snapshot of the default state; open in a browser. |
| `previews/*.png` | Screenshots of each screen at 1440 wide. |
| `tokens.css` | Design tokens as CSS custom properties (Lantern + 4 proposed themes), ember and bracket helpers. |
| `assets/bison.svg` | The bison mark from bydlak.dev. |
| `assets/fonts/` | Rubik Mono One, Source Sans 3, Space Mono (SIL OFL, licences included) and `fonts.css`. |
| `source/*.dc.html` | The original canvas sources. Templated (`{{ hole }}`, `<sc-for>`, `<sc-if>`), with the screen logic in a `Component` class. Read these for behaviour: Skills description parsing, theme colour mixing, toggles. |

### How to read the screens

- Every value is an inline style. Treat those as the measured spec (sizes, gaps, colours), then build real components on `tokens.css`. Do not copy inline styles into the app.
- Hex values in the screens map 1:1 to tokens: `#0b0a08` is `--bg`, `#ffa600` is `--accent`, and so on (table in `tokens.css`).
- Screens are fluid: a root of `100vh` with a sidebar and panels that wrap at narrow widths. Designed at 1440 × 960.
- Sample data (session names, timestamps, file counts, diff, terminal output) is illustrative unless the table at the end says it is real.

## Design language

Taken from bydlak.dev's own CSS variables: warm black `#0b0a08`, parchment text `#f3e9d6`, lantern amber `#ffa600`, teal `#3fb3a6`.

- **Colour rule:** amber means act, attention or live. Teal means verified or local. Nothing else gets a hue. Red-orange `--danger` is only for failed.
- **Type:** Rubik Mono One for page titles (uppercase, `-0.05em`, ending in a full stop: `SKILLS.`) and for 11–13px panel labels (`+0.04em`). Source Sans 3 for everything you read. Space Mono for code, commands, ids, node numbers and metadata. Commands and file paths are amber mono.
- **Voice:** dry, short, exact, like the site. Say what happened, then what is open. "Billing unknown." Never "Oops!". Unknown stays unknown, never zero.

### Signatures

- **Corner brackets.** Two 2px amber L shapes, top-left and bottom-right (from the site's install box). Use them only on the one thing about to act: the composer, the diff being applied, the selected theme preview. `.brackets` in `tokens.css`.
- **Ember.** A 1.8s amber pulse. Only for work running right now; it stops when the run ends. Respect `prefers-reduced-motion`.
- **Lantern glow.** One soft amber radial behind the composer and the empty state. A setting can turn it off (Appearance).

## App shell (every screen)

```
┌ title bar 46px: bison + BYDLAK │ tabs: sessions │ divider │ tools │ + │ search ⌘K │ split ┐
├ rail 56 ┬ sessions sidebar 248 (⌘B) ┬ main ─────────────────────────┬ panel 320 ┤
│         │                            │                              │           │
└ status bar 26px: 127.0.0.1:8420 · branch · index · MCP · mode · version ───────┘
```

- **Rail.** The top button toggles the sessions sidebar (⌘B; dashed outline when hidden). A divider, then Project (night watch + skills), Files, Terminal, Browser, then Settings and the avatar at the bottom.
- **Sessions sidebar = every session.** Grouped Live / Today / This week; sub-agents nest under the session that spawned them (dashed connector). The active session's row is highlighted; rows already open in a tab show a small `open` label. Replaces the old History tab.
- **Tabs = the working set.** Session tabs first (dot: filled amber = live, hollow = idle, dashed = draft), then a divider, then tool tabs with icons (Project, Workbench, Settings). The active tab has a 2px amber underline and a close ×. Closing a tab never ends a session; it stays in the sidebar.
- **+ menu.** New agent, Terminal, Files, Browser, Blog, plus Split right / Split down.
- **Sidebar visibility.** Open on Session, New session and Project; hidden on Workbench and Settings, which need the width.

## Screens

### Session: `screens/session.html`
- **Header:** eyebrow `Session · started HH:MM`, title, a `7 scheduled · 1 live` chip, and Export /canvas.
- **Thread:** anchored to the newest turn.
  - **Your messages:** "Edit and resubmit from here". Double-click the message does the same; this exists today, the visible button is new.
  - **Agent turns:** a tool-row list (`read`/`edit` with path, +/− counts, timing or "approved by you"), then prose, then cards.
  - **Standing obligation card:** title, a one-line summary, guardrails as a two-column checklist, the co-author trailer in mono, and "Full instruction".
  - **Run report card:** status badge, title, `node #N · HH:MM`, a one-line claim, evidence rows (command in amber mono | result), a warning callout on an amber tint, and "Still open" items as dashed chips.
- **Live dock** above the composer: the running sub-agent, its current step, step progress, node and elapsed time, and Watch.
- **Composer** (with brackets and glow):
  - attached `@file` chips and a textarea, whose placeholder mentions @ and /
  - mode switch Inspect / Approve / Run. Run fills amber, because unrestricted should look different.
  - the provider / model picker
  - the context ring: hover shows estimated input, headroom and window, independent of billing
  - attach, dictate, and send (amber)
- **Right panel:** the run's scheduled tasks (✓ done, ember live, ○ on deps), then Context (ring + input / headroom / billing).
- **Interactive in source:** the mode switch also updates the status bar.

### New session: `screens/new-session.html`
Empty state:
- bison mark, `WHAT'S THE JOB?`, and a line with repo, branch, index and MCP context
- the composer with the `/` menu open: built-ins (/plan /goal /recurring /ralph /canvas), then a "Skills · invoked by name" group with an "All skills →" link
- "Pick up where you left off" cards
- default model `openai / gpt-6.2-astra`, as in your current New Agent screen

### Project › Night watch: `screens/project-night-watch.html`
Your Agent activity, redesigned. The Project tab has a sub-switcher: Night watch | Skills.
- **Head:** `3 STANDING. 2 RUNNING.`
- **Obligation cards**, text verbatim:
  - cadence chip: `on deps` or `every 5m0s`
  - state chip `condition held`, shown as-is
  - `#155`-style references as amber mono chips
  - comment and remove buttons
  - when the text begins "When #N has finished", that clause is repeated as the card's Condition line
- **Runs grouped by node:** one card per node with a 6-slot strip (25m ago → now, latest slot pulsing while running), then the raw run list ("Every run", spinner on running ones).

### Project › Skills: `screens/project-skills.html`
- **List** (left): name (mono), scope badge, and the description's first sentence with ellipsis, grouped "Standalone" and "Compound engineering · ce-".
- **Detail** (right): name and scope, summary, then two actions: "Use in a new session" and "Mention in <open session>".
  - **Use it when / Not for / Limits / Reach for another skill:** split out of the description by sentence. Nothing is added.
  - **Related skill chips:** skill names found in the text. A chip is clickable when that skill is in the list.
  - A dashed "Version & updates · R7, not built yet" block: pinning and rollback, startup-only updates, never auto-run repo hooks.
- **Filter:** by name or description, and scope All / Global / This repo, with an empty state.
- **Parsing rules:** in `source/Skills.dc.html` → `parse()`.

### Workbench: `screens/workbench.html`
- **Left pane:** the delegated agent you are watching. Step grid, tool rows, a diff card with brackets, run/drive rows linking to the panes on the right, and steer input with Stop.
- **Right, top:** the terminal, labelled "shared with node #31".
- **Right, bottom:** the browser.
  - An amber bar: "Agent is driving. You're watching. Clicks and keys pass to it." with a Take over button.
  - The page under test, with the element the agent is about to click outlined and labelled `click · step 14`.
- The + menu is shown open; the sessions sidebar is hidden, with its "Show sessions ⌘B" tooltip.

### Settings › General: `screens/settings-general.html`
- **Notifications:** System notifications, Completion sound, Spoken responses (descriptions verbatim). Turning on spoken responses greys out the completion sound and shows "Replaced by spoken responses".
- **Agent:** Default model (`launch default`; "applies at the next bydlak start" in amber) and Subagent model (picker plus a clear ×; unset follows the main model).
- A link to Appearance, where the theme moved.

### Settings › Appearance: `screens/settings-appearance.html`
- **Themes:** five bydlak theme cards with mini previews (Lantern default, Moss, Ember, Fog, Birch light). Then the 24 classic editor themes as compact chips with three dots each (background, text, accent).
- **Live preview card:** renders the picked theme. Classic themes derive surface, line and muted colours by mixing (`mix()` in `source/Settings.dc.html`).
- **Display:** Lantern glow, Display type for headings, Density (Comfortable / Compact), Code size 12 / 13 / 14.

### System sheet: `screens/system.html`
Colour tokens, type scale, check states, controls, signatures, context ring tooltip, run report anatomy, and voice. Use it as the component checklist.

## Components to build

| Component | Notes |
|---|---|
| Tab (session / tool) | Dot or icon, label, active underline, close ×; divider between groups. |
| Sidebar session row | Title, model and task count meta, `open` label, live ember, nested sub-agent rows. |
| Check state badge | ✓ PASSED (teal), ✕ FAILED (danger), ⊘ BLOCKED (amber), ○ NOT CHECKED (dashed, never shown as passed, stale after a byte change), LIVE (ember), ❚❚ CONDITION HELD (dashed, neutral). Shape + word always travel with colour. |
| Cadence chip | `on deps` (link icon) and `every 5m0s` (repeat icon), mono 11px pill. |
| Tool row | Status, verb (read / edit / run / drive), mono target, right meta. |
| Run report card | Order is fixed: status · claim · evidence (command → result) · warnings · still open. |
| Obligation card | Verbatim text with reference chips, cadence, state, condition line, comment / remove. |
| Mode switch | Segmented Inspect / Approve / Run. Run is amber-filled. |
| Context ring | 22px in the composer, 44–56px in panels. Tooltip: input est., headroom, window, auto-compact. |
| Composer | Chips, textarea, mode, model, ring, attach, mic, send. Brackets and glow. |
| Switch | 40×22. Amber track when on, outlined when off. Real `role="switch"`. |
| Corner brackets / ember / glow | `tokens.css` helpers. |

## Data the redesign needs (check the backend has it)

1. **Structured run reports.** Today reports arrive as plain text. The cards need status, title, node, time, claim, evidence `[{command, result}]`, warnings `[]` and open items `[]`. Either the run emits this or a parser extracts it. Without it, fall back to the text in the same card shell.
2. **Guardrails on obligations** as a list rather than prose (Session card). The Night watch cards work with the plain text you have today.
3. **Per-run outcome.** The run list shows only node + time. The node strips would show passed / failed per slot if runs recorded it; until then slots are neutral.
4. **Sub-agent step progress** (`step 2/4`) for the live dock and Workbench.
5. **Session grouping metadata:** parent session for sub-agents, live / idle, and open-in-tab state.

## What is real, derived, proposed

| Real (in your app today) | Derived (your data, rearranged) | Proposed (new) | Planned, not built |
|---|---|---|---|
| Session tabs, split right / down, + menu (agent, terminal, files, browser, blog) | Skills detail sections (split from descriptions) | Sessions sidebar, left rail, ⌘K, all shortcuts | Skill versions, pinning, rollback, startup-only updates (R7) |
| History list, Agent activity (obligations: on deps / every 5m0s / condition held; runs by node) | Night watch condition line, runs grouped by node | Structured report and obligation cards, live dock, step progress | Patch-bound check states passed / failed / blocked / not checked (R8): used in the design as the shared vocabulary |
| Skills tab (name, Global scope, description) | Session panel short task names (R1–R8) | Mode switch in the composer (modes exist as CLI options) | |
| Composer with model / provider, attach, mic, context ring (R5, local) | | Themes Moss / Ember / Fog / Birch, Appearance settings | |
| Settings General: notifications, default / subagent model; Provider; Secrets; 24 themes | | Settings pages MCP servers, Commands, Memory | |
| Edit and resubmit a message (double-click) | | Skills in the / menu, Use / Mention buttons, scope filter | |
| Terminal, agent-driven Chrome, /canvas, /blog, @ files, MCP, code index (from bydlak.dev) | | Workbench steer / stop, Take over, "shared with node" | |

Invented sample data: the 1,284 indexed files, "3 MCP servers", `v0.9`, timestamps, the Go diff, the terminal output, session names other than the roadmap one, and the "Morning report · 07:00" card in the Session panel.

## Open questions

- **"condition held":** does it mean "still waiting" or "the condition was met"? The UI shows it verbatim and neutral until this is settled.
- **What `#155`, `#157`, `#162` and `#196` refer to:** nodes, missions or issues? They should link somewhere.
- **The Session panel** shows the earlier R1–R8 overnight run; Night watch shows the current missions. Align them to one data source.
- **Repo-scoped skills:** do they exist, and where do they live?

## Accessibility

- Text contrast is at least 4.5:1, including 11px labels: `--faint` is the floor on `--bg` and `--surface`.
- Real `<button>`, `<a>`, `<input>` and `<label>`; `aria-pressed` on toggles and `role="switch"` on switches; every icon-only button has an `aria-label`.
- Colour never carries meaning alone: every state has a shape and a word.
- The ember stops under `prefers-reduced-motion`.
