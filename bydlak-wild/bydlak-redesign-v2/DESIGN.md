# bydlak UI v2: design brief

Read `CHANGES.md` first: it is the work list. This file explains the thinking, so you can make good calls where the list is silent.

## Why v2

v1 looked good as static previews and bad in the app. The previews were full of made-up, ideal data. The real app has empty states, runs with no recorded outcome, and dozens of sessions. Three things broke:

- **Hierarchy collapsed.** Everything was 13px except one 60px headline.
- **Boxes everywhere.** Every element had a 1px border, so screens read as wireframes.
- **Amber everywhere.** Links, commands, skill names, headings and the message box ring were all amber, so nothing stood out.

v2 keeps v1's structure (tabs + sessions sidebar, Project tab with Night watch and Skills, Settings) and the brand (bydlak.dev's warm black, parchment, lantern amber, the bison). It changes how quiet things are.

## Principles

1. **It is a document, not a dashboard.** A session reads top to bottom like a page: your message, the agent's words, tables, code. Tool work folds into one line until you ask for it.
2. **Space before lines, lines before boxes.** Separate with whitespace first, then a 1px rule. Only interactive surfaces get a box: the message box, menus, your own message bubble, settings groups and code wells.
3. **One amber thing per area.** Amber means "this one": the active tab, the selected row, the primary action, live work. If two things in view are amber, one of them is wrong.
4. **Two type sizes that matter.** 15px for reading, 22px for where you are. Everything else is 11–13px metadata in Space Mono or 13–14px UI text.
5. **The brand lives in a few moments.** The bison, the BYDLAK wordmark, the New session hero (`WHAT'S THE JOB?` over a low lantern glow), the corner brackets on a focused message box, and the ember pulse on live work. Nowhere else.
6. **Draw what the API has.** No outcome, no outcome slot. No obligations, one sentence saying how to make one. Ids such as `sess-…` live in tooltips, not on the page.

## Screens (`screens/`)

| File | What it shows |
|---|---|
| `session.html` | The real "what is in this repo?" session: header with facts, your message, 10 tool steps folded into one line, the answer with its table, the quiet end-of-turn line, the message box at rest. |
| `new-session.html` | Empty state: hero, real context line, the / menu (built-ins plus skills), resume cards from real sessions and mission #205. |
| `project-night-watch.html` | Missions from `/api/plan` with step statuses (9 done, 1 failed, 1 cancelled), the standing-obligations empty state, recent runs grouped by owning chat. |
| `project-skills.html` | Skill list and detail; names parchment, only the selection amber. |
| `settings-general.html` | Focus, Notifications, Agent. Copy matches what you shipped. |
| `settings-appearance.html` | Themes with corrected "passed" colours, the classic themes, live preview. |
| `states.html` | Interactive states: work list (collapsed / expanded / running), message box (idle / focused / working), sidebar folding, turn endings, your message on hover. |
| `system.html` | Tokens, type, check states, controls. |

Everything shown is real data from this host, except where `states.html` needs an example of a state that did not occur. The live session "Fix the flaky ws test" and the "provider returned 429" failure are samples.

## Tokens (`tokens.css`)

- Variable names match v1.
- New: the type scale (`--size-*`) and a `.composer` class that adds the corner brackets on focus only.
- Fixed: `--accent-2` per theme, so "passed" never looks like the accent.
- Lantern stays the default; the other four themes are optional.
- `assets/fonts/` bundles Rubik Mono One, Source Sans 3 and Space Mono (SIL OFL) for offline use.

## Accessibility

- Every text colour on its background is at least 4.5:1; `--faint` (`#8a8273`) is the floor.
- Status is never colour alone: ✓ ✕ – ● ○ plus a word.
- Real buttons, links and inputs throughout; `aria-expanded` on the work list and folded sidebar rows; `role="switch"` on switches.
- The ember pulse stops under `prefers-reduced-motion` and when Focus mode is on.

## Sources

`source/*.dc.html` are the design-canvas originals: templates whose behaviour lives in each file's `Component` class (skills description parsing, theme mixing, settings switches). `screens/` are the same screens rendered to plain HTML.
