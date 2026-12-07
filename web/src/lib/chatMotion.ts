import { getHostPreferences, subscribeHostPreferences } from "./hostSettings";
import {
  burstSparks, driftSpark, motionBudget, owningSystem, particleAt, sparkRoom, workSpark,
  MAX_SPARKS, type MotionSystem, type Particle,
} from "./motionParticles";

// Index = Particle.color.
const PALETTE = ["--accent", "--accent-hover", "--text", "--muted"];
let canvas: HTMLCanvasElement | undefined;
let context: CanvasRenderingContext2D | null = null;
let frame: number | null = null;
let width = 0, height = 0, scale = 0;
let theme = "";
let colors: string[] = [];
let generation = 0;
let shown: MotionSystem | null = null;
let hostPane: HTMLElement | null = null;

type Spark = Particle & { owner: Element; system: MotionSystem };
type Emitter = { owner: HTMLElement; kind: "drift" | "work"; since: number; next: number };
const sparks: Spark[] = [];
const emitters: Emitter[] = [];
const animations = new Map<Animation, { pane: HTMLElement; target: HTMLElement | SVGElement; cleanup?: () => void }>();

function level() {
  return document.hidden ? "off" : getHostPreferences().effectiveJuice;
}

function clear() {
  context?.clearRect(0, 0, width, height);
  if (canvas) {
    canvas.hidden = true;
    delete canvas.dataset.system;
    delete canvas.dataset.sparks;
  }
  shown = null;
}

function removeAnimation(animation: Animation) {
  const entry = animations.get(animation);
  animations.delete(animation);
  animation.cancel();
  entry?.cleanup?.();
}

/** Drop everything on screen. Held emitters stay registered and start again on `kick`. */
function cancelAll() {
  generation++;
  if (frame !== null) cancelAnimationFrame(frame);
  frame = null;
  sparks.length = 0;
  clear();
  for (const animation of animations.keys()) removeAnimation(animation);
}

function kick() {
  if (frame === null && level() !== "off" && (emitters.length > 0 || sparks.length > 0) && ensureCanvas()) {
    frame = requestAnimationFrame(render);
  }
}

export function initChatMotion() {
  let juice = getHostPreferences().effectiveJuice;
  subscribeHostPreferences(() => {
    const next = getHostPreferences().effectiveJuice;
    if (juice !== next) {
      cancelAll();
      kick();
    }
    juice = next;
  });
  // A hidden tab pauses everything; an ambient effect resumes on return, a
  // one-shot that was cut short does not replay.
  const restart = () => { cancelAll(); kick(); };
  document.addEventListener("visibilitychange", restart);
  window.addEventListener("pagehide", cancelAll);
  window.addEventListener("resize", restart);
}

export function cancelChatMotion(pane: HTMLElement) {
  for (const [animation, entry] of animations) {
    if (entry.pane === pane) removeAnimation(animation);
  }
  for (let i = sparks.length - 1; i >= 0; i--) {
    if (pane.contains(sparks[i].owner)) sparks.splice(i, 1);
  }
}

/**
 * Keep an ambient emitter running for `owner` until the returned release is
 * called: "drift" on the New session screen, "work" while a turn runs. Only
 * one emitter draws at a time (work before drift, newest first).
 */
export function holdSparks(owner: HTMLElement, kind: "drift" | "work"): () => void {
  const emitter: Emitter = { owner, kind, since: performance.now(), next: 0 };
  emitters.push(emitter);
  kick();
  return () => {
    const i = emitters.indexOf(emitter);
    if (i >= 0) emitters.splice(i, 1);
    const now = performance.now();
    for (const spark of sparks) {
      if (spark.owner === owner && spark.system === kind) retire(spark, now);
    }
  };
}

/** Fade a spark out over a moment from wherever it is now. */
function retire(spark: Spark, now: number) {
  const state = particleAt(spark, now);
  if (!state) return;
  Object.assign(spark, {
    x: state.x, y: state.y, born: now, life: 280, opacity: state.alpha,
    fade: "out", sway: 0, vx: spark.vx / 2, vy: spark.vy / 2, gravity: 0,
  });
}

function visible(element: Element) {
  return element.isConnected && !element.closest("[hidden]") && element.getClientRects().length > 0;
}

function ensureCanvas() {
  if (!canvas) {
    canvas = document.createElement("canvas");
    canvas.className = "wild-motion-canvas";
    canvas.setAttribute("aria-hidden", "true");
    canvas.hidden = true;
    context = canvas.getContext("2d");
    if (context) document.body.append(canvas);
  }
  return context !== null;
}

function activeEmitter(): Emitter | undefined {
  const budget = motionBudget(level());
  let pick: Emitter | undefined;
  for (const emitter of emitters) {
    if (budget[emitter.kind] === 0 || !visible(emitter.owner)) continue;
    if (!pick || (emitter.kind === "work") > (pick.kind === "work") ||
      (emitter.kind === pick.kind && emitter.since >= pick.since)) pick = emitter;
  }
  return pick;
}

function newestOneShot(): Spark | undefined {
  let pick: Spark | undefined;
  for (const spark of sparks) {
    if ((spark.system === "burst" || spark.system === "snort") && (!pick || spark.born >= pick.born)) pick = spark;
  }
  return pick;
}

function emit(emitter: Emitter, now: number) {
  const budget = motionBudget(level());
  if (now < emitter.next) return;
  const alive = sparks.reduce((n, s) => n + (s.system === emitter.kind ? 1 : 0), 0);
  if (sparkRoom(alive, 1, budget[emitter.kind]) === 0 || sparkRoom(sparks.length, 1) === 0) return;
  if (emitter.kind === "drift") {
    const rect = emitter.owner.getBoundingClientRect();
    sparks.push({ ...driftSpark(rect, now, Math.random), owner: emitter.owner, system: "drift" });
    emitter.next = now + 320;
  } else {
    const composer = emitter.owner.querySelector(".chat-composer") ?? emitter.owner;
    const rect = composer.getBoundingClientRect();
    sparks.push({ ...workSpark(rect, now, Math.random), owner: emitter.owner, system: "work" });
    emitter.next = now + (budget.work > 2 ? 520 : 900);
  }
}

function render(now: number) {
  frame = null;
  if (level() === "off" || !context || !canvas) { cancelAll(); return; }
  const states = new Map<Spark, NonNullable<ReturnType<typeof particleAt>>>();
  for (let i = sparks.length - 1; i >= 0; i--) {
    const state = particleAt(sparks[i], now);
    if (state) states.set(sparks[i], state);
    else sparks.splice(i, 1);
  }
  const oneShot = newestOneShot();
  const emitter = oneShot ? undefined : activeEmitter();
  const system = owningSystem(oneShot?.system ?? null, emitter ? [emitter.kind] : []);
  if (emitter) {
    const before = sparks.length;
    emit(emitter, now);
    for (const spark of sparks.slice(before)) states.set(spark, particleAt(spark, now)!);
  }
  if (sparks.length === 0) {
    if (!emitter) { clear(); return; }
    frame = requestAnimationFrame(render);
    return;
  }

  // The New session drift and the bison's snort sit behind the hero, inside
  // the pane under its forest; work and bursts draw over the page.
  if (system) {
    hostPane = system === "drift" ? emitter?.owner ?? null
      : system === "snort" ? oneShot?.owner.closest<HTMLElement>(".chat-primary") ?? null : null;
  }
  const paneOwner = hostPane?.isConnected ? hostPane : null;
  const host = paneOwner ?? document.body;
  if (canvas.parentElement !== host) {
    if (paneOwner) paneOwner.prepend(canvas);
    else document.body.append(canvas);
  }
  canvas.toggleAttribute("data-in-pane", host !== document.body);
  const box = host === document.body ? { left: 0, top: 0, width: innerWidth, height: innerHeight } : host.getBoundingClientRect();
  const dpr = Math.min(window.devicePixelRatio || 1, 2);
  if (width !== box.width || height !== box.height || scale !== dpr) {
    width = box.width;
    height = box.height;
    scale = dpr;
    canvas.width = Math.ceil(width * scale);
    canvas.height = Math.ceil(height * scale);
    context.setTransform(scale, 0, 0, scale, 0, 0);
  }
  const root = document.documentElement;
  if (theme !== root.dataset.theme || colors.length === 0) {
    theme = root.dataset.theme ?? "";
    // Resolve through an element: tokens such as --accent-hover are
    // color-mix() over other tokens, which a canvas cannot parse.
    const probe = document.createElement("i");
    probe.hidden = true;
    root.append(probe);
    colors = PALETTE.map((token) => {
      probe.style.color = `var(${token})`;
      return getComputedStyle(probe).color;
    });
    probe.remove();
  }
  if (system && shown !== system) canvas.dataset.system = shown = system;
  if (canvas.dataset.sparks !== String(sparks.length)) canvas.dataset.sparks = String(sparks.length);
  canvas.hidden = false;
  context.clearRect(0, 0, width, height);
  for (const spark of sparks) {
    const state = states.get(spark);
    if (!state) continue;
    context.globalAlpha = state.alpha;
    context.fillStyle = colors[spark.color];
    context.beginPath();
    context.arc(state.x - box.left, state.y - box.top, state.radius, 0, Math.PI * 2);
    context.fill();
  }
  frame = requestAnimationFrame(render);
}

/**
 * Start a one-shot: the sparks of whatever was running fade out fast, and the
 * oldest make room if the new effect would pass the cap.
 */
function oneShot(owner: Element, system: "burst" | "snort", fresh: Particle[]) {
  if (fresh.length === 0 || !ensureCanvas()) return;
  const now = performance.now();
  for (const spark of sparks) {
    if (spark.system !== system) retire(spark, now);
  }
  const overflow = sparks.length + fresh.length - MAX_SPARKS;
  if (overflow > 0) sparks.splice(0, overflow);
  for (const particle of fresh.slice(0, MAX_SPARKS)) sparks.push({ ...particle, owner, system });
  kick();
}

/**
 * The short burst from a ✓ when a live turn is answered or a plan step
 * finishes on screen. Call it only for a live event, never on replay.
 */
export function completionBurst(origin: Element | null, at: "center" | "start" = "center") {
  const juice = level();
  if (!origin || juice === "off" || !visible(origin)) return;
  const rect = origin.getBoundingClientRect();
  const x = at === "start" ? rect.left + Math.min(6, rect.width / 2) : rect.left + rect.width / 2;
  oneShot(origin, "burst", burstSparks(x, rect.top + rect.height / 2,
    motionBudget(juice).burst, performance.now(), Math.random));
}

function play(pane: HTMLElement, target: HTMLElement | SVGElement | null, frames: Keyframe[], options: KeyframeAnimationOptions, cleanup?: () => void) {
  if (!target?.animate || !visible(target) || level() === "off") { cleanup?.(); return; }
  for (const [animation, entry] of animations) {
    if (entry.target === target) removeAnimation(animation);
  }
  const animation = target.animate(frames, options);
  animations.set(animation, { pane, target, cleanup });
  animation.onfinish = animation.oncancel = () => {
    if (animations.has(animation)) removeAnimation(animation);
  };
}

/** The bison's snort: a hop, a breath from the snout and dust under the hooves. */
export function snort(king: HTMLElement) {
  const pane = king.closest<HTMLElement>(".chat-primary");
  const juice = level();
  if (!pane || juice === "off" || !visible(king)) return;
  const rect = king.getBoundingClientRect();
  const total = motionBudget(juice).snort;
  const dust = Math.floor(total / 4);
  const breath = total - dust * 2;
  const r = Math.random, born = performance.now();
  const puff = (x: number, y: number, kind: "breath" | "dust"): Particle => ({
    x: x + (kind === "dust" ? (r() - .5) * 28 : 0), y, born,
    vx: kind === "breath" ? 75 + r() * 120 : (r() - .45) * 120,
    vy: kind === "breath" ? (r() - .7) * 65 : -30 - r() * 65,
    gravity: 35, life: 360 + r() * 310, radius: 3 + r() * 5, opacity: .32,
    color: kind === "breath" ? 2 : 3, puff: true,
  });
  oneShot(king, "snort", [
    ...Array.from({ length: breath }, () => puff(rect.left + rect.width * .975, rect.top + rect.height * .27, "breath")),
    ...Array.from({ length: dust }, () => puff(rect.left + rect.width * .32, rect.bottom - 4, "dust")),
    ...Array.from({ length: dust }, () => puff(rect.left + rect.width * .72, rect.bottom - 4, "dust")),
  ]);
  play(pane, king, [{ translate: "none" }, { translate: juice === "wild" ? "0 -10px" : "0 -4px" }, { translate: "none" }],
    { duration: 420, easing: "ease-out" });
}

function snapshot(element: HTMLElement, pane: DOMRect) {
  const rect = element.getBoundingClientRect();
  const clone = element.cloneNode(true) as HTMLElement;
  clone.removeAttribute("id");
  for (const child of clone.querySelectorAll("[id]")) child.removeAttribute("id");
  clone.inert = true;
  clone.setAttribute("aria-hidden", "true");
  clone.classList.add("chat-motion-ghost");
  Object.assign(clone.style, {
    left: `${rect.left - pane.left}px`, top: `${rect.top - pane.top}px`,
    width: `${rect.width}px`, height: `${rect.height}px`,
  });
  return clone;
}

/**
 * The first send from New session: the hero fades, the bison trots off and
 * the message box glides down to its place under the thread. Later sends have
 * no effect of their own; the working sparks start with the turn.
 */
export function acceptedChatSend(pane: HTMLElement | null, launch: boolean): (() => void) | undefined {
  if (!launch || !pane || level() === "off" || !visible(pane)) return;
  const composer = pane.querySelector<HTMLElement>(".chat-composer");
  if (!composer) return;
  const revision = generation;
  const from = composer.getBoundingClientRect();
  const bounds = pane.getBoundingClientRect();
  const ghosts = Array.from(pane.querySelectorAll<HTMLElement>(
    ".chat-new-hero, .chat-resume, .chat-command-inline",
  ), (element) => snapshot(element, bounds));
  return () => {
    if (revision !== generation || level() === "off" || !visible(pane)) return;
    const wild = level() === "wild";
    const layer = pane.querySelector(".chat-motion-layer");
    if (!layer || pane.hasAttribute("data-fresh") || !composer.isConnected) return;

    const to = composer.getBoundingClientRect();
    const fold = ghosts.some((ghost) => ghost.classList.contains("chat-command-inline"));
    const glide = wild ? 420 : 220;
    const delay = fold ? (wild ? 160 : 70) : 0;
    play(pane, composer, [{ translate: `0 ${from.top - to.top}px` }, { translate: "none" }],
      { duration: glide, delay, fill: "backwards", easing: "cubic-bezier(.2,.8,.25,1)" });
    play(pane, pane.querySelector<SVGElement>(".chat-forest"), [{ opacity: 1 }, { opacity: 0 }],
      { duration: wild ? 640 : 290, easing: "ease-in" });
    play(pane, pane.querySelector<HTMLElement>(".chat-motion-arrival"),
      [{ opacity: 0, translate: "0 6px" }, { opacity: 1, translate: "none" }], { duration: 220, easing: "ease-out" });

    for (const ghost of ghosts) {
      layer.append(ghost);
      if (ghost.classList.contains("chat-new-hero")) {
        const king = ghost.querySelector<HTMLElement>(".chat-king");
        if (king) {
          const rect = king.getBoundingClientRect();
          play(pane, king, [{ translate: "none", opacity: 1 }, { translate: "-10px 0", opacity: 1, offset: .19 },
            { translate: `${wild ? bounds.right - rect.left + 20 : 32}px 0`, opacity: 0 }],
          { duration: wild ? 640 : 240, easing: "ease-in", fill: "forwards" });
        }
        play(pane, ghost.querySelector("h1"), [{ opacity: 1 }, { opacity: 0 }], { duration: 180, fill: "forwards" });
        play(pane, ghost.querySelector("p"), [{ opacity: 1 }, { opacity: 0 }], { duration: 180, delay: 40, fill: "backwards" });
        play(pane, ghost, [{ opacity: 1 }, { opacity: 0 }], { duration: wild ? 640 : 240 }, () => ghost.remove());
      } else {
        const command = ghost.classList.contains("chat-command-inline");
        play(pane, ghost, command ? [{ opacity: 1, scale: "1 1" }, { opacity: 0, scale: "1 0" }]
          : [{ opacity: 1 }, { opacity: 0 }],
        { duration: command ? delay : 180, delay: command ? 0 : 80, easing: "ease-out" }, () => ghost.remove());
      }
    }
  };
}
