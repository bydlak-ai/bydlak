import type { JuiceLevel } from "./api.ts";

export type Particle = {
  x: number; y: number; vx: number; vy: number; gravity: number;
  born: number; life: number; radius: number; opacity: number; color: number;
  puff: boolean;
  /** "in-out" eases in and out (a drifting spark); the default fades out from birth. */
  fade?: "out" | "in-out";
  /** Sideways wander in px, for sparks that drift rather than fly. */
  sway?: number;
  phase?: number;
};

export function particleAt(p: Particle, now: number) {
  const age = Math.max(0, now - p.born);
  if (age >= p.life) return null;
  const t = age / 1000;
  const progress = age / p.life;
  return {
    x: p.x + p.vx * t + (p.sway ? p.sway * Math.sin(t * 1.7 + (p.phase ?? 0)) : 0),
    y: p.y + p.vy * t + p.gravity * t * t / 2,
    radius: p.radius * (p.puff ? 1 + progress : 1),
    alpha: p.opacity * (p.fade === "in-out" ? Math.sin(Math.PI * progress) : (1 - progress) ** 2),
  };
}

/** Every spark on screen at once, across all effects. */
export const MAX_SPARKS = 24;

/** The particle systems: one owns the screen at a time. */
export type MotionSystem = "drift" | "work" | "burst" | "snort";

export type MotionBudget = {
  /** Ambient sparks on the New session screen (0 = none). */
  drift: number;
  /** Most working sparks alive at once (0 = none). */
  work: number;
  /** Sparks in one completion burst (0 = none). */
  burst: number;
  /** Puffs and dust in one snort (0 = none). */
  snort: number;
  /** Whether the New session forest layers drift apart. */
  parallax: boolean;
};

const BUDGETS: Record<JuiceLevel, MotionBudget> = {
  off: { drift: 0, work: 0, burst: 0, snort: 0, parallax: false },
  calm: { drift: 0, work: 2, burst: 5, snort: 6, parallax: false },
  wild: { drift: 16, work: 4, burst: 8, snort: 13, parallax: true },
};

/** Which effects a juice level allows, and how many sparks each may use. */
export function motionBudget(juice: JuiceLevel): MotionBudget {
  return BUDGETS[juice];
}

/** How many more sparks may join `alive` without passing `limit` or the global cap. */
export function sparkRoom(alive: number, wanted: number, limit = MAX_SPARKS) {
  return Math.max(0, Math.min(wanted, limit - alive, MAX_SPARKS - alive));
}

/**
 * The one system that may own the screen: a one-shot (burst, snort) while its
 * sparks are alive, else live work, else the ambient drift.
 */
export function owningSystem(oneShot: MotionSystem | null, emitters: Iterable<"drift" | "work">): MotionSystem | null {
  if (oneShot) return oneShot;
  let drift = false;
  for (const kind of emitters) {
    if (kind === "work") return "work";
    drift = true;
  }
  return drift ? "drift" : null;
}

type Box = { left: number; top: number; width: number; height: number };
type Random = () => number;

/** A slow ember rising through the lower half of the New session screen, past the hero. */
export function driftSpark(box: Box, now: number, r: Random): Particle {
  return {
    x: box.left + r() * box.width,
    y: box.top + box.height * (.4 + r() * .6),
    vx: (r() - .5) * 8, vy: -(28 + r() * 26), gravity: 0,
    born: now, life: 8000 + r() * 5000,
    radius: 1.1 + r() * 1.4, opacity: .45 + r() * .4,
    color: r() < .7 ? 0 : 1, puff: false, fade: "in-out",
    sway: 4 + r() * 10, phase: r() * Math.PI * 2,
  };
}

/** A spark lifting off the top edge of the message box while the agent works. */
export function workSpark(box: Box, now: number, r: Random): Particle {
  return {
    x: box.left + box.width * (.15 + r() * .7),
    y: box.top + 2,
    vx: (r() - .5) * 10, vy: -(26 + r() * 24), gravity: 0,
    born: now, life: 1500 + r() * 900,
    radius: 1 + r() * 1.2, opacity: .55 + r() * .35,
    color: r() < .75 ? 0 : 1, puff: false, fade: "in-out",
    sway: 2 + r() * 4, phase: r() * Math.PI * 2,
  };
}

/** One short burst from a finished mark: `count` sparks, gone in about half a second. */
export function burstSparks(x: number, y: number, count: number, now: number, r: Random): Particle[] {
  return Array.from({ length: count }, (_, i) => {
    const angle = (i / count) * Math.PI * 2 + r() * .5;
    const speed = 50 + r() * 50;
    return {
      x, y, born: now, life: 380 + r() * 160,
      vx: Math.cos(angle) * speed, vy: Math.sin(angle) * speed - 25, gravity: 120,
      radius: 1 + r() * 1.1, opacity: .9, color: i % 2, puff: false,
    };
  });
}
