import assert from 'node:assert/strict';
import { test } from 'node:test';
import { particleAt } from '../src/lib/motionParticles.ts';

const particle = {
  x: 10, y: 20, vx: 80, vy: -40, gravity: 80,
  born: 100, life: 500, radius: 4, opacity: .8, color: 0, puff: true,
};

test('particle position, size, and fade use elapsed time, not the number of frames', () => {
  const at = (hz) => {
    for (let i = 0; i < hz / 4; i++) particleAt(particle, 100 + i * 1000 / hz);
    return particleAt(particle, 350);
  };
  assert.deepEqual(at(60), { x: 30, y: 12.5, radius: 6, alpha: .2 });
  assert.deepEqual(at(120), at(60));
  assert.equal(particleAt({ ...particle, puff: false }, 350).radius, 4);
});

test('particles never gain age or opacity from a pre-birth frame or survive expiration', () => {
  assert.deepEqual(particleAt(particle, 99), { x: 10, y: 20, radius: 4, alpha: .8 });
  assert.ok(particleAt(particle, 599));
  assert.equal(particleAt(particle, 600), null);
  assert.equal(particleAt(particle, 5000), null);
});
