export type Particle = {
  x: number; y: number; vx: number; vy: number; gravity: number;
  born: number; life: number; radius: number; opacity: number; color: number;
  puff: boolean;
};

export function particleAt(p: Particle, now: number) {
  const age = Math.max(0, now - p.born);
  if (age >= p.life) return null;
  const t = age / 1000;
  const progress = age / p.life;
  return {
    x: p.x + p.vx * t,
    y: p.y + p.vy * t + p.gravity * t * t / 2,
    radius: p.radius * (p.puff ? 1 + progress : 1),
    alpha: p.opacity * (1 - progress) ** 2,
  };
}
