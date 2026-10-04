import { getHostPreferences, subscribeHostPreferences } from "./hostSettings";
import { particleAt, type Particle } from "./motionParticles";

const MAX_PARTICLES = 192;
const PALETTE = ["--accent", "--accent-hover", "--danger", "--text", "--muted"];
let canvas: HTMLCanvasElement | undefined;
let context: CanvasRenderingContext2D | null = null;
let frame: number | null = null;
let width = 0, height = 0, scale = 0;
let theme = "";
let colors: string[] = [];
let generation = 0;
const particles: (Particle & { pane: HTMLElement })[] = [];
const animations = new Map<Animation, { pane: HTMLElement; target: HTMLElement | SVGElement; cleanup?: () => void }>();

function level() {
  return document.hidden ? "off" : getHostPreferences().effectiveJuice;
}

function clear() {
  context?.clearRect(0, 0, width, height);
  if (canvas) canvas.hidden = true;
}

function removeAnimation(animation: Animation) {
  const entry = animations.get(animation);
  animations.delete(animation);
  animation.cancel();
  entry?.cleanup?.();
}

function cancelAll() {
  generation++;
  if (frame !== null) cancelAnimationFrame(frame);
  frame = null;
  particles.length = 0;
  clear();
  for (const animation of animations.keys()) removeAnimation(animation);
}

export function initChatMotion() {
  let juice = getHostPreferences().effectiveJuice;
  subscribeHostPreferences(() => {
    const next = getHostPreferences().effectiveJuice;
    if (juice !== next) cancelAll();
    juice = next;
  });
  document.addEventListener("visibilitychange", cancelAll);
  window.addEventListener("pagehide", cancelAll);
  window.addEventListener("resize", cancelAll);
}

export function cancelChatMotion(pane: HTMLElement) {
  for (const [animation, entry] of animations) {
    if (entry.pane === pane) removeAnimation(animation);
  }
  for (let i = particles.length - 1; i >= 0; i--) {
    if (particles[i].pane === pane) particles.splice(i, 1);
  }
  if (particles.length === 0 && frame !== null) {
    cancelAnimationFrame(frame);
    frame = null;
    clear();
  }
}

function visible(element: HTMLElement | SVGElement) {
  return element.isConnected && !element.closest("[hidden]") && element.getClientRects().length > 0;
}

function render(now: number) {
  frame = null;
  if (level() === "off" || !context || !canvas) { cancelAll(); return; }
  const dpr = Math.min(window.devicePixelRatio || 1, 2);
  if (width !== innerWidth || height !== innerHeight || scale !== dpr) {
    width = innerWidth;
    height = innerHeight;
    scale = dpr;
    canvas.width = Math.ceil(width * scale);
    canvas.height = Math.ceil(height * scale);
    context.setTransform(scale, 0, 0, scale, 0, 0);
  }
  const root = document.documentElement;
  if (theme !== root.dataset.theme || colors.length === 0) {
    theme = root.dataset.theme ?? "";
    const style = getComputedStyle(root);
    colors = PALETTE.map((token) => style.getPropertyValue(token).trim());
  }
  context.clearRect(0, 0, width, height);
  for (let i = particles.length - 1; i >= 0; i--) {
    const p = particles[i];
    const state = particleAt(p, now);
    if (!state) { particles.splice(i, 1); continue; }
    context.globalAlpha = state.alpha;
    context.fillStyle = colors[p.color];
    context.beginPath();
    context.arc(state.x, state.y, state.radius, 0, Math.PI * 2);
    context.fill();
  }
  if (particles.length > 0) frame = requestAnimationFrame(render);
  else canvas.hidden = true;
}

type Burst = "send" | "breath" | "dust";
function burst(pane: HTMLElement, kind: Burst, x: number, y: number) {
  const juice = level();
  if (juice === "off") return;
  if (!canvas) {
    canvas = document.createElement("canvas");
    canvas.className = "wild-motion-canvas";
    canvas.setAttribute("aria-hidden", "true");
    canvas.hidden = true;
    context = canvas.getContext("2d");
    if (context) document.body.append(canvas);
  }
  if (!context) return;
  const count = kind === "send" ? 26 : kind === "breath" ? 14 : 9;
  const born = performance.now();
  const end = Math.min(MAX_PARTICLES, particles.length + (juice === "calm" ? Math.ceil(count / 3) : count));
  const r = Math.random;
  for (let i = 0; particles.length < end; i++) {
    const angle = r() * 2 * Math.PI;
    const speed = 80 + r() * 190;
    particles.push({
      pane, x: x + (kind === "dust" ? (r() - .5) * 28 : 0), y, born,
      vx: kind === "send" ? Math.cos(angle) * speed : kind === "breath" ? 75 + r() * 120 : (r() - .45) * 120,
      vy: kind === "send" ? Math.sin(angle) * speed - 35 : kind === "breath" ? (r() - .7) * 65 : -30 - r() * 65,
      gravity: kind === "send" ? 410 : 35,
      life: 360 + r() * 310,
      radius: kind === "send" ? 1.5 + r() * 2.5 : 3 + r() * 5,
      opacity: kind === "send" ? .94 : .32,
      color: kind === "send" ? i % 4 : kind === "breath" ? 3 : 4,
      puff: kind !== "send",
    });
  }
  canvas.hidden = false;
  frame ??= requestAnimationFrame(render);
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

function shake(pane: HTMLElement, power: number) {
  if (level() !== "wild") return;
  play(pane, document.getElementById("root"), [
    { translate: "none" }, { translate: `${power}px -1px` }, { translate: `${-power}px 1px` },
    { translate: "1px 0" }, { translate: "none" },
  ], { duration: 230, easing: "ease-out" });
}

export function snort(king: HTMLElement) {
  const pane = king.closest<HTMLElement>(".chat-primary");
  if (!pane || level() === "off" || !visible(king)) return;
  const rect = king.getBoundingClientRect();
  burst(pane, "breath", rect.left + rect.width * .975, rect.top + rect.height * .27);
  burst(pane, "dust", rect.left + rect.width * .32, rect.bottom - 4);
  burst(pane, "dust", rect.left + rect.width * .72, rect.bottom - 4);
  play(pane, king, [{ translate: "none" }, { translate: level() === "wild" ? "0 -10px" : "0 -4px" }, { translate: "none" }],
    { duration: 420, easing: "ease-out" });
  shake(pane, 4);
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

export function acceptedChatSend(pane: HTMLElement | null, launch: boolean): (() => void) | undefined {
  if (!pane || level() === "off" || !visible(pane)) return;
  const composer = pane.querySelector<HTMLElement>(".chat-composer");
  if (!composer) return;
  const origin = (composer.querySelector(".chat-composer-submit") ?? composer).getBoundingClientRect();
  burst(pane, "send", origin.left + origin.width / 2, origin.top + origin.height / 2);
  if (!launch) shake(pane, 3);

  const revision = generation;
  const from = launch ? composer.getBoundingClientRect() : null;
  const bounds = launch ? pane.getBoundingClientRect() : null;
  const ghosts = bounds ? Array.from(pane.querySelectorAll<HTMLElement>(
    ".chat-new-hero, .chat-resume, .chat-command-inline",
  ), (element) => snapshot(element, bounds)) : [];
  return () => {
    if (revision !== generation || level() === "off" || !visible(pane)) return;
    const wild = level() === "wild";
    const button = composer.querySelector<HTMLElement>(".chat-composer-submit");
    play(pane, button, [{ scale: "1" }, { scale: wild ? "1.16" : "1.06" }, { scale: "1" }], { duration: 320 });
    const layer = pane.querySelector(".chat-motion-layer");
    if (!layer || !from || !bounds || pane.hasAttribute("data-fresh") || !composer.isConnected) return;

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
          burst(pane, "dust", rect.left + rect.width * .35, rect.bottom - 4);
          burst(pane, "dust", rect.left + rect.width * .7, rect.bottom - 4);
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
