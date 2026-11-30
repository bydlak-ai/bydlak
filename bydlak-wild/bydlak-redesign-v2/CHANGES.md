# bydlak UI v2: what to change

You already built v1. It looks bad in use for three reasons:
- **Type:** everything is one small size.
- **Boxes and amber:** almost everything has a border or is amber.
- **Fake data:** v1 was designed for made-up data, so real empty states and real runs look broken.

This file lists the fixes in priority order. Each item is one self-contained change (roughly one PR) with exact values, the data it reads, and a **Done when** check.

- **Reference screens:** `screens/*.html`, which open in any browser and use the real data from this host. Interactive states are in `screens/states.html`.
- **Tokens:** `tokens.css`, a drop-in replacement whose variable names match v1.
- **Out of scope:** the Workbench screen. It is unchanged from v1; leave it.

## Rules that apply everywhere

1. **One amber thing per area.** Amber (`--accent`) may be used only for:
   - the active tab underline
   - the selected item in a list or menu
   - the primary button and an enabled Send button
   - live work (the ember dot)
   - focus brackets and a switch that is on

   Everything else is parchment:
   - links → `--text-2`, underline on hover
   - inline code → `--text` on `--surface-2`
   - command names, skill names and section headings → `--text` / `--text-2`
2. **No boxes around regions.** Thread content, lists and panels sit on the canvas, separated by space and 1px `--line` rules. Only these get a surface and a border: the message box, menus/popovers, the user's own message bubble, settings groups, and code wells.
3. **Rubik Mono One** only for the BYDLAK wordmark, 11px panel labels (`+0.04em`), and the New session hero. Everything else is Source Sans 3, plus Space Mono for code and metadata.
4. **Design for the data that exists.** If a field is not in the API, do not draw a slot for it. Empty states say what to do next, in one sentence.

---

## 1. Lantern by default; fix "passed" colours in themes
- New profiles start on `lantern`. **Do not change a user's saved choice:** this machine is set to Moss, and it stays Moss.
- `--accent-2` (passed / verified) must never equal or resemble `--accent`. New values, already in `tokens.css`:
  - Moss `#4fb3a0` (was amber `#ffa600`)
  - Ember `#6fd6c8` (was `#ffc46b`)
  - Fog `#7fb069` (was amber `#ffa600`)
  - Birch unchanged
  - Classic editor themes always use `#3fb3a6` for passed, never their own accent.
- Today the app sets `--color-green` inline from the theme; map it from `--accent-2` instead.
- **Done when:** a fresh profile opens in Lantern, and in every theme a ✓ PASSED badge is a different colour from the active tab underline.

## 2. Type scale
Today body text is 13px and the session title 14.6px, so everything is the same size. Set:

| Use | Size / weight | Font |
|---|---|---|
| Body, thread prose | 15px / 400, line-height 1.5 (prose 1.6) | Source Sans 3 |
| Session and page titles | 22px / 700, line-height 1.25 | Source Sans 3 |
| Mission and card titles | 17px / 600 | Source Sans 3 |
| Sidebar rows, list rows, tabs | 14px (active 600) | Source Sans 3 |
| Descriptions, buttons, menu items | 13px | Source Sans 3 |
| Metadata (model, times, counts) | 12px; 11px in the sidebar | Space Mono |
| Code, paths, commands | 12–13px | Space Mono |
| Panel labels (`MISSIONS`, `RECENT RUNS`) | 11px, `+0.04em`, `--faint` | Rubik Mono One |

- **Done when:** DevTools shows a 15px body, a 22px `h1` on every page, and 14px sidebar row titles.

## 3. Page titles
- Replace the display-font titles `0 STANDING. 0 RUNNING.`, `SKILLS.`, `GENERAL.` and `APPEARANCE.` with sentence-case 22px/700 titles: "Night watch", "Skills", "General", "Appearance".
- Under the title goes one Space Mono 12px `--faint` line of facts. The New session hero `WHAT'S THE JOB?` stays.
- **Done when:** Rubik Mono One appears only in the wordmark, the panel labels and the New session hero.

## 4. Message box (composer)
- **At rest:** `--surface` background, 1px `--line-strong` border (`#3a3328`), radius 12px, no box-shadow.
- **Focused:** the border becomes `--line-dashed` (`#4a4134`), and the two corner brackets appear (2px amber L, 30×20, top-left and bottom-right). Use the `.composer` class in `tokens.css`. Remove today's amber border and the `0 0 0 1px` amber ring.
- **Send button:** `--line` background with a `--faint` icon while empty; amber (`--accent`, `--accent-ink` icon) once there is text. While the agent works, Stop replaces Send and the bar shows `● Working · step N`.
- **Done when:** with the box focused there is no amber outline at all, just the two corners. See `screens/states.html` §2.

## 5. Thread layout
- **Column:** max-width 820px, padding 28px 32px; 26px between turns.
- **Your message:** right-aligned bubble (`--surface`, radius `12 12 4 12`, max-width 80%). Under it, 12px `--faint` text: `You · 00:53 · Edit and resubmit`. Keep double-click to edit.
- **Assistant turns:** an 18px bison and "bydlak" 13px/600 label, then prose with no box around it.
- **Tables in answers:** no outer border. Headers 12px/600 `--faint` with a `--line-strong` rule under them, 1px `--line` between rows, code cells in `--text`, not amber.
- **Session header:**
  - title 22px; meta line `gpt-6.2-sol · started 00:53 · ~/devel/michalbe/bydlak · wild-redesign`
  - the worktree check becomes a small dashed pill in the header (`○ Worktree not checked ↻`), not a full-width bar
  - Export is a secondary button
- **Done when:** `screens/session.html` and the live "what is in this repo?" session look the same, give or take the real scroll position.

## 6. Work list: collapse tool calls
Today every tool call is its own bordered card with its output open, which makes a turn a stack of boxes.
- **Grouping:** consecutive `tool_calls` in a turn, across assistant events that have no text between them, become one disclosure line:
  `› ✓ Worked through 10 steps   2 lists · 6 reads · 2 commands`
  - Count by tool name: `ls`→lists, `read`→reads, `bash`→commands, anything else → `N <name>`.
  - The ✓ is `--accent-2` once all results are back.
- **Default:** collapsed once the turn is complete. While the turn is running it is open, the header reads `● Working · step N`, and the newest row is live (amber verb).
- **Rows** (expanded): verb (Space Mono 12, `--faint`, 44px column) + target (`Args.path` or `Args.command`, Space Mono 12) + `Args.description` (13px `--faint`). A 1px `--line` rule runs down the left, with no boxes.
- **Output:** each row's `tool_result.content` is hidden until you click the row, then it shows in a code well (`--surface`, radius 8, Space Mono 12, `--muted`).
- **Data:** `GET /api/sessions/:id/events`. `assistant.tool_calls[] {Name, Args}` pairs with `tool_result` by `call_id`.
- **Done when:** "what is in this repo?" shows exactly one line for its 10 steps. See `screens/states.html` §1.

## 7. End of turn
- Replace the boxed "Turn complete (answered)" with one quiet 12px line: Space Mono `--faint` `Answered · 10 steps`, then text actions Copy and /canvas.
- Stopped: `Stopped by you · 4 steps · Resume`. Failed: `--danger` with the reason and Retry.
- **Data:** `turn_state {state, reason}`.
- **Done when:** a finished turn has no border around its status. See `screens/states.html` §4.

## 8. Sidebar
- **Top row:** the filter input and a New session button side by side. Drop the big `SESSIONS` label; the rail button already says it.
- **Section labels:** "Today", "This week" at 12px/600 `--faint`, sentence case, not uppercase.
- **Rows:** no box and no dot for idle sessions. Title 14px `--text-2`, ellipsis; meta Space Mono 11px `--faint` (`gpt-6.2-sol · 00:53`, or `gpt-6.2-astra · 11 sub-agents ›`).
  - Active row: `--surface-2` background, title `--text` 600.
  - Live sessions get the ember dot.
  - Sessions open in a tab get `· open`.
- **Fold scheduled runs:** never one row per run.
  - Today: runs from `/api/activity` with `kind: "scheduled"` whose `chat` is not in `/api/sessions` show as seven "Run for #205" rows.
  - Show one row per mission instead: `↻ Scheduled runs · mission #205`, meta `7 runs, folded · last 23h ago ›`. Unfolded, it lists the runs as small rows (`run · 23h ago · stale`).
- **Done when:** the seven "Run for #205" rows are one row. See `screens/states.html` §3.

## 9. Night watch
- **Head:** "Night watch" (22px) plus a computed fact line: `Nothing standing · nothing running · last run 12h ago`.
- **Layout:** two columns, Missions (3fr) and Standing obligations + Recent runs (2fr), 40px gap. No cards.
- **Missions:** one block per plan, from `GET /api/plan/<run.node>`, which the app already calls for 205 and 206.
  - **Header:** `mission #205 · from <owning chat title>` (Space Mono 12, the chat title links to the chat). Then `plan.title` up to " per " as a 17px/600 title, and the rest as a Space Mono 12px subtitle.
  - **Status bar:** one segment per node, 6px tall, coloured by `status` (see the table below). Beside it: `9 done · 1 failed · 1 cancelled`.

    | `status` | Segment colour |
    |---|---|
    | done | `--accent-2` |
    | failed | `--danger` |
    | cancelled | `--line-strong` |
    | running | `--accent` with the ember |
    | pending | `--line` |
  - **Node rows:** `#node` (Space Mono 12), status glyph (✓ ✕ – ● ○), the `goal` on one line, and the `outcome` under it (Space Mono 11, `--faint`, one line). The failed row has a faint `--danger` tint (`rgba(255,138,107,.06)`).
  - A plan with a single node collapses to one row: `› #206 <title> · 1 cancelled`.
- **Standing obligations, empty:**

  > "Nothing standing." (15px)
  > "Obligations show up here when a chat or a mission schedules one, on deps or on a timer. Add one from any chat with `/recurring`." (13px `--muted`)

  When there are obligations, keep the v1 obligation rows, minus their boxes: cadence chip, `condition held` chip, the text verbatim, and `#refs` in Space Mono that link to their plan node.
- **Recent runs:**
  - **Grouping:** group `/api/activity` runs by (`chat`, `kind`, `node`). The row title is the owning chat's title, or `Scheduled runs · mission #N` when the chat is not in `/api/sessions`.
  - **Meta line:** Space Mono 11 `delegated · 12 runs · 12h ago` or `scheduled · mission #206 · 6 runs · 24h ago`.
  - **Right side:** `● live` if any run is `active`, a dashed `stale` pill if `stale`, otherwise `idle`.
  - **Interaction:** the whole row opens the owning chat; `All 30 runs ›` opens the flat list.
- **Remove:** the empty run strips (runs have no outcome, so the slots were always empty), the repeated "Open owning chat" links, and raw `sess-…` ids (keep them in a tooltip or the detail view).
- **Done when:** `screens/project-night-watch.html` matches, using the live data from `/api/plan/205`.

## 10. Skills
- **List:** skill names in `--text`; only the selected one is amber.
- **Detail:** section labels ("Use it when", "Reach for another skill") 13px/600 `--text-2`, arrows `--faint`.
- **Actions:** the primary amber button "Use in a new session", and an outlined secondary `Mention in "<open session title>"`. Not small mono outlines.
- **Title:** see #3.
- **Done when:** the list shows exactly one amber name.

## 11. Settings
- Section headings ("Focus", "Notifications", "Agent", "bydlak themes"…) 14px/600 `--text-2`, not amber.
- The menu stays as you shipped it: General, Appearance, Providers, Secrets vault.
- Focus mode stays (it already ships); it should also stop the ember pulse (`[data-focus-mode] .ember`).
- Titles per #3. Theme cards and preview use the fixed `--accent-2` from #1.
- **Done when:** the only amber on a settings page is switches that are on, the selected theme ring, and the active tab.

## 12. New session
- **Keep:** the hero.
- **Context line:** `In ~/devel/michalbe/bydlak on wild-redesign. Nothing leaves 127.0.0.1.`
- **/ menu:** command and skill names in `--text`; only the highlighted row is amber.
- **Message box:** no mode switch for now; the modes are CLI options and the composer has no UI for them.
- **"Pick up where you left off" cards** come from real data:
  - the latest mission (`9 of 11 done`, first failed step)
  - the latest session
  - the most active parent session (sub-agent count)
- **Done when:** `screens/new-session.html` matches.

---

## Quick self-check (paste in DevTools on any screen)

```js
// Count visible elements painted amber (text, background or border).
// Rule of thumb: at most one per area. Switches that are on don't count.
[...document.querySelectorAll('body *')].filter(e => {
  const c = getComputedStyle(e), a = 'rgb(255, 166, 0)';
  return e.getClientRects().length && [c.color, c.backgroundColor, c.borderTopColor, c.borderBottomColor].includes(a);
}).map(e => e.textContent.trim().slice(0, 40) || e.tagName);
```

## Data used by the screens (all from this host, read-only)

| UI | Endpoint and fields |
|---|---|
| Sidebar sessions | `/api/sessions` → `{id, title, model, created_at, updated_at}` |
| Runs, folding, Night watch | `/api/activity` → `runs[] {id, chat, kind: delegate\|scheduled, node?, active, stale, updated_at}`, `standing[]` |
| Missions | `/api/plan/:id` → `{plan, title, chat, nodes[] {node, seq, goal, status, outcome, attempts[]}}` |
| Work list, turn end | `/api/sessions/:id/events` → `user`, `assistant {text, tool_calls[] {ID, Name, Args}}`, `tool_result {call_id, content}`, `turn_state {state, reason}` |
| Header meta, status bar | `/api/host` → `{workspace, branch, version}` |
