# bydlak wild: implementation steps

The third pass of the bydlak UI redesign. It keeps the original design in `../bydlak-redesign/` (layout, fonts, wording, amber and teal, corner brackets) and adds the żubr as the main character, game-like motion and a Focus mode. This file tells an implementing agent what to build, in what order, and how to check each step.

**Precedence.** `../bydlak-redesign/DESIGN.md` still wins for behaviour, data and wording. This file wins for the mascot, motion, transitions and Focus mode. If they disagree on anything else, ask.

## Read first

| File | What it is |
|---|---|
| `../bydlak-redesign/DESIGN.md` | The spec: shell, screens, components, data needs. Read all of it. |
| `tokens.css` | Theme tokens: Lantern (default), Moss, Ember, Fog, Birch. Every colour comes from here. |
| `wild.css` | The new layer: mascot, forest, stamps, hovers, switches, dropdowns, + menu, tab birth, page transitions, Focus mode. |
| `wild.js` | The motion engine: one canvas with fireflies, sparks, bursts, confetti, dust, the stampede, the snort, shake, count-up. |
| `flow.js` | Navigation feel: + menu, new tab, slash list, model dropdown, new session → session, Focus mode toggle. |
| `tools/parts.py` | Builds the mascot SVG symbols, the forest and the crown from `../bydlak-redesign/assets/bison.svg`. |
| `screens/new-session.html`, `screens/session.html` | The two screens with the full treatment. Use them as the reference. |

The screens are static mocks with inline styles copied from the original. Do not copy inline styles or the `!important` overrides in `wild.css` into the app: they exist only to beat those inline styles. Build real components on the tokens.

To preview: `python3 tools/serve.py` from the repo root, then open `http://127.0.0.1:8765/bydlak-wild/screens/new-session.html`. Add `?theme=moss` (or ember, fog, birch) to switch themes, and `?focus` to preview Focus mode.

## Rules that hold everywhere

1. **Fun in the frame, facts in the reports.** Chrome, labels and motion can play. Evidence, commands, numbers, node ids, verbatim obligation text and "unknown" never change.
2. **Motion only answers a real event.** Nothing celebrates, shakes or sparkles on a timer. The only ambient motion is the fireflies and the mascot's breathing, and Focus mode removes both.
3. **Colours only from tokens.** No hex values in components, the mascot included. Five themes must work.
4. **Focus mode and reduced motion turn off all decorative motion** (step 8). Every new effect must check them.

## Step 1. Themes

- Load `tokens.css`. Set the theme with `data-theme` on the root element (`lantern`, `moss`, `ember`, `fog`, `birch`). Apply it before first paint, so there is no flash.
- Add the derived tokens from the top of `wild.css`: `--groove-1..3`, `--zubr-fur`, `--zubr-hide`, `--zubr-ground`, `--forest-near`, `--forest-far`.
- **Check:** switch through all five themes on every screen. Nothing stays amber in Moss or Fog, and Birch (light) is readable. `grep -E '#[0-9a-f]{6}'` over your components finds only token files and the classic theme swatches in Appearance.

## Step 2. The mascot

- Build one SVG sprite with two symbols, as `tools/parts.py` does: `#bydlak-mark` (the full logo tile with brackets and `>_`) and `#bydlak-zubr` (the bison alone, no tile). Fills use `style="fill:var(--zubr-fur)"` and `var(--zubr-hide)`; the tile uses `var(--zubr-ground)`. Then the mascot follows the theme for free.
- Use it with `<svg class="mark"><use href="#bydlak-mark"/></svg>`. **Do not put a `viewBox` on the outer `<svg>`**: that shifts the art by the symbol's viewBox origin (about 70px at 300px wide).
- Places: the title bar brand (22px), agent turns in the thread (22px), the sessions sidebar next to sub-agents (`.herd-zubr`, 22×17), and the king on New session (220×170, with the crown and the "♛ king of the wilderness" stamp).
- The canvas needs the bison as an image for the stampede: `readTheme()` in `wild.js` serialises `#bydlak-zubr` with the current colours into a data URL. Call it again whenever the theme changes.
- **Check:** in every theme the mark, the king and the herd are recoloured, and the king sits centred in his box.

## Step 3. Settings that motion reads

- **Focus mode**, a boolean, in Settings → General, first section ("Focus"). Store it with the other settings in `~/.bydlak/config.json`, which the settings screen already says it saves to. The mock uses `localStorage["bydlak-focus"]`. Apply it as `data-focus` on the root element before first paint.
- **Juice level**, `off | calm | wild`, default `wild`. It is read by `wild.js` (`localStorage["bydlak-juice"]` in the mock). It has no UI yet: it belongs on the Appearance screen (step 10). Focus mode and `prefers-reduced-motion` both force `off`.
- **Check:** turning Focus mode on takes effect at once, without a reload, and survives a restart.

## Step 4. The motion engine

Port `wild.js` as a module with the same API: `burst`, `confetti`, `shake`, `pop`, `stampede`, `snort`, `dust`, `refresh`, `readTheme`, `level`.

- One fixed full-window canvas, `pointer-events: none`, z-index 90. Menus and dropdowns sit above it (95, 96).
- Movement is **time-based**, not per frame, so speed is the same at 60 and 120 Hz. Stop spawning when the tab is hidden.
- Colours come from tokens (`readTheme`), never literals.
- Shake moves the app root, never `body` or the SVG sprite. Power: 3 for send, 4 for the snort, 5 for the stampede, 6–7 for a failure (that card only, not the app).
- Wire effects to **real events** in the app, not to page load:

| Event in the app | Effect | Where |
|---|---|---|
| A message is sent | `burst` from the send button, `shake(…, 3)`, `pop` the button | composer |
| Mode switched to Run | `stampede()`: the herd runs along the bottom, with dust and a shake | mode switch |
| The king is clicked (New session only) | `snort()`: breath from the nostrils, a hop, dust under the hooves | mascot |
| A check report arrives with PASSED | `confetti` from its badge, **once per report** | thread |
| A check report arrives with FAILED | `shake` that card only | thread |
| A number changes (counts, context %) | count up, then `pop` | panels |
| A sub-agent is running | sparks from its herd icon and its live dot (`data-spark`) | sidebar, dock |

- **Check:** each effect fires once per event. Re-rendering a report must not fire confetti again (this needs the event in step 11).

## Step 5. Running vs idle

Sparks and the grazing animation mean "this is working right now".

- Only elements of something that is running get `data-spark`. When the run ends, remove it or set `data-state="idle"`: no sparks, the herd icon stops grazing and dims to 55%.
- The ember pulse (from the original design) follows the same rule.
- **Check:** finish a sub-agent. Its sparks stop within half a second and its icon goes still.

## Step 6. Components and states

All of these are in `wild.css`. Rebuild them as real components.

- **Hover, press and focus** on every interactive element:
  - Tabs: brighter text and a faint background.
  - Rail icons: `--surface-2`.
  - Sidebar rows: `--surface-2`.
  - Slash options: `--selected`, and the command nudges right.
  - Cards: lift 3px with an amber offset shadow.
  - Send: grows to 1.08 and glows.
  - Everything: scales to 0.96 on press.
  - Keyboard focus: a 2px amber outline.
- **Switches** follow `aria-checked`, and the knob springs.
- **Mode switch**: the pressed state follows clicks. Run when pressed is amber on `--accent-ink`. The status bar should show the new mode too (not wired in the mock).
- **Model dropdown** (every button that ends in a ▾):
  - It opens as a list grouped by provider, with a ✓ on the current model and a "Providers and keys in Settings →" footer.
  - It opens upward when there's no room below (as in the composer), and the chevron rotates.
  - Arrow keys, Enter and Esc work. Choosing a model updates the button and pops it.
  - **Fill it from the configured providers.** The mock lists only the sample models already in the screens.
- **+ menu in the tab bar**:
  - Items: New agent, Terminal, Files, Browser, Blog, then Split right, Split down. These are the items from DESIGN.md. The shortcuts shown in the mock (⌘N, ⌘J, ⌘\) are proposals; check them against the app's real keybindings.
  - It springs open and the + rotates into ×. Arrow keys work, and Esc or a click outside closes it.
- **Tab birth**: New agent, or the + next to SESSIONS, inserts a tab that grows from zero width with a spinning dashed draft dot (about 380 ms). The screen follows.
- **Slash list**:
  - It shows only while the prompt starts with `/` and filters as you type (prefix match; substring match from two letters).
  - It hides when nothing matches or the text isn't a command, and folds open or closed (260 / 200 ms).
  - Clicking an option puts the command in the prompt.
  - Commands render in amber Space Mono, prose in Source Sans.
- **Forest**: a static pine treeline pinned to the bottom of the main column on New session, behind the content. It must stay on the floor whatever the content height does. In the mock that is `main { display: flex; flex-direction: column }` with the forest last.

## Step 7. Moving between screens

The mock uses cross-document View Transitions. In a single-page app, use `document.startViewTransition()` with the same names:

| Name | Element | Behaviour |
|---|---|---|
| `titlebar`, `rail`, `sessions`, `campfire` | shell parts | stay put |
| `active-tab` | the active tab | glides to the new active tab |
| `composer` | the composer | glides from its place to the new one |
| root | the rest | old fades up and out (220 ms), new rises in (380 ms) |

**New session → session**, on send (button or Enter):
1. The slash list folds away, if open.
2. The żubr winds up and charges off to the right with his crown (640 ms, ease-in), kicking dust.
3. Everything in the column except the composer and forest fades in place, 40 ms apart, **without reflow**.
4. After the list has folded, the composer slides straight down to where the session's composer sits: 18px above the bottom of the column, 420 ms.
5. Open the session. The composer finishes its glide, then the thread lands turn by turn (each 80 ms after the last).

- In Focus mode or reduced motion, all of this is instant.
- **Check:** with a short prompt and with the slash list open, the forest never moves and nothing reflows before the switch.

## Step 8. Focus mode

**Off:**
- every particle (fireflies, sparks, bursts, confetti, dust)
- the stampede and the snort
- every shake
- the breathing żubr, the crown bob and the grazing herd
- entrance animations
- page transitions
- the decorative stamp
- hover lifts and press scaling

**Stays:**
- hover colours and focus outlines
- progress (hoofprints, counts)
- the live dot (steady, not pulsing)
- the static żubr, crown and forest
- every control and keyboard path

While Focus mode is on, a teal `focus` chip sits in the status bar. Clicking it turns Focus mode off, so nobody wonders why the app went still.

**Check:** with Focus mode on, switch to Run, send a message, open a report that passed. Nothing moves except what you click. Switching Focus mode off brings the fireflies back without a reload.

## Step 9. What each screen has today

| Screen | State |
|---|---|
| New session | Done: the king, the forest, the slash list, the model dropdown, the launch. |
| Session | Done: the herd icon, the mode switch, the model dropdown, the arrival. The PASSED confetti and FAILED shake are specified in step 4 but not yet placed in the mock. |
| Night watch, Skills, Workbench, Settings → Appearance, System | Shared layer only: the themed mark, the campfire stripe, the herd icon, hovers and transitions. |
| Settings → General | Shared layer, the Focus mode switch and the model dropdowns. |

## Step 10. Proposals not built yet

Ask before building these:
- **Night watch:** the żubr on a ridge under the moon, with stars in the particle layer (`body[data-sky=night]` is already supported by `wild.js`).
- **Session:** the overnight run as a hoofprint trail (the `.hooves` component exists), and a "✓ PASSED" stamp on reports.
- **Workbench:** "the herd has the reins" while an agent drives the browser.
- **Appearance:** themes shown as żubr portraits, and the juice dial (off / calm / wild).

## Step 11. Data the app must provide

Everything in DESIGN.md "Data the redesign needs", plus:

1. **Running or idle per sub-agent and per session**, as events, so sparks start and stop (step 5).
2. **A "report arrived" event with its result**, so confetti or the failure shake fires once, not on every render.
3. **Mode changes as events**, so the stampede fires on the switch, not on load.
4. **The model list from the configured providers**, for the dropdowns.
5. **Settings persistence** for Focus mode and the juice level.

## Final checklist

- [ ] All five themes on every screen; no hex in components.
- [ ] Mascot recoloured in every theme; herd image rebuilt on theme change.
- [ ] Every effect fires once per real event and never on load alone.
- [ ] Sparks stop when work stops.
- [ ] Focus mode and `prefers-reduced-motion` both turn off everything listed in step 8, live, and Focus mode persists.
- [ ] Every interactive element has hover, press and keyboard focus states; the dropdowns and the + menu work by keyboard.
- [ ] New session → session: the forest stays put, the composer glides, nothing reflows before the switch.
- [ ] Console clean; 60 fps during the stampede on a laptop.
