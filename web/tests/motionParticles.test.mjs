import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  burstSparks, driftSpark, MAX_SPARKS, motionBudget, owningSystem, particleAt, sparkRoom, workSpark,
} from '../src/lib/motionParticles.ts';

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

test('juice levels: wild has every effect, calm drops the drift and keeps work at two, off has none', () => {
  const wild = motionBudget('wild'), calm = motionBudget('calm'), off = motionBudget('off');
  assert.equal(MAX_SPARKS, 24);
  assert.ok(wild.drift >= 12 && wild.drift <= 20, 'New session drift is 12–20 sparks');
  assert.equal(wild.work, 4);
  assert.equal(wild.burst, 8);
  assert.equal(wild.parallax, true);
  assert.deepEqual(calm, { drift: 0, work: 2, burst: 5, snort: 6, parallax: false });
  assert.deepEqual(off, { drift: 0, work: 0, burst: 0, snort: 0, parallax: false });
  for (const level of [wild, calm]) {
    for (const effect of ['drift', 'work', 'burst', 'snort']) assert.ok(level[effect] <= MAX_SPARKS);
    assert.ok(level.work >= 2, 'working shows at least two sparks');
  }
  assert.ok(calm.burst < wild.burst, 'calm has the smaller completion burst');
});

test('spark room never passes the effect limit or the global cap', () => {
  assert.equal(sparkRoom(0, 8), 8);
  assert.equal(sparkRoom(20, 8), 4);
  assert.equal(sparkRoom(24, 1), 0);
  assert.equal(sparkRoom(30, 1), 0);
  assert.equal(sparkRoom(3, 1, 4), 1);
  assert.equal(sparkRoom(4, 1, 4), 0);
  assert.equal(sparkRoom(2, 5, 40), 5);
});

test('one system owns the screen: a live one-shot, then work, then the drift', () => {
  assert.equal(owningSystem(null, []), null);
  assert.equal(owningSystem(null, ['drift']), 'drift');
  assert.equal(owningSystem(null, ['drift', 'work']), 'work');
  assert.equal(owningSystem('burst', ['work']), 'burst');
  assert.equal(owningSystem('snort', ['drift']), 'snort');
});

test('drift and work sparks rise and fade in and out; a burst is short and fades from birth', () => {
  let seed = 1;
  const r = () => (seed = (seed * 16807) % 2147483647) / 2147483647;
  const box = { left: 0, top: 500, width: 800, height: 100 };
  for (const make of [driftSpark, workSpark]) {
    const spark = make(box, 0, r);
    assert.equal(particleAt(spark, 0).alpha, 0, 'no pop at birth');
    assert.ok(particleAt(spark, spark.life / 2).alpha > 0);
    assert.ok(particleAt(spark, spark.life / 2).y < spark.y, 'rises');
    assert.ok(spark.x >= box.left && spark.x <= box.left + box.width);
  }
  const burst = burstSparks(100, 100, 8, 0, r);
  assert.equal(burst.length, 8);
  for (const spark of burst) {
    assert.ok(spark.life <= 600, 'about half a second');
    assert.equal(particleAt(spark, 0).alpha, spark.opacity);
  }
});
