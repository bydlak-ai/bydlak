/* bydlak wild: the żubr's game feel, layered on the original screens.
   Rule: motion only answers a real event. Fun in the frame, facts in the reports.
   - fireflies        drift and blink over the forest (stars too on night pages). Atmosphere only.
   - sparks           rise from work running right now ([data-spark]).
   - burst / confetti a real success: a send, a passed check ([data-celebrate]).
   - stampede         Run mode switched on: the herd thunders across the bottom, the screen shakes.
   - snort            click the king ([data-king]): a puff of breath and a stomp. Just for fun, costs nothing.
   - shake            a failure shakes only its own card ([data-fail]).
   - count            numbers that change tick up and pop ([data-count]).
   Levels: off | calm | wild, stored as localStorage "bydlak-juice". prefers-reduced-motion forces off. */
(() => {
  const REDUCED = matchMedia("(prefers-reduced-motion: reduce)").matches;
  const focus = () => document.documentElement.hasAttribute("data-focus");      // Focus mode (Settings → General) wins over everything
  const level = () => (REDUCED || focus() ? "off" : localStorage.getItem("bydlak-juice") || "wild");
  // colours come from the active theme, so Lantern, Moss, Ember, Fog and Birch all just work
  let FIRE = [], PARTY = [];
  const zubr = new Image();
  function readTheme() {
    const cs = getComputedStyle(document.documentElement), v = (n) => cs.getPropertyValue(n).trim();
    FIRE = [v("--accent"), v("--accent-hover"), v("--danger"), v("--text")];
    PARTY = [...FIRE, v("--accent-2")];
    const sym = document.getElementById("bydlak-zubr");              // the herd for the stampede, in theme colours
    if (sym) zubr.src = "data:image/svg+xml," + encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="255 115 1040 800">${sym.innerHTML
      .replace(/var\(--zubr-fur\)/g, v("--accent")).replace(/var\(--zubr-hide\)/g, v("--text"))}</svg>`);
  }

  const canvas = document.createElement("canvas");
  canvas.setAttribute("aria-hidden", "true");
  Object.assign(canvas.style, { position: "fixed", inset: "0", width: "100%", height: "100%", pointerEvents: "none", zIndex: "90" });
  const ctx = canvas.getContext("2d");
  let W = 0, H = 0;
  const resize = () => { const d = Math.min(devicePixelRatio || 1, 2); W = innerWidth; H = innerHeight; canvas.width = W * d; canvas.height = H * d; ctx.setTransform(d, 0, 0, d, 0, 0); };

  const parts = [], flies = [], herd = [];
  const night = () => document.body.dataset.sky === "night";
  const add = (p) => { if (parts.length < 700) parts.push(p); };

  function seed() {
    flies.length = 0;
    const L = level(); if (L === "off") return;
    const n = (L === "wild" ? 1 : .4) * (night() ? 110 : 34);
    for (let i = 0; i < n; i++) {
      const star = night() && i < n * .65;
      flies.push({ star, x: Math.random() * W, y: star ? Math.random() * H * .6 : H * .35 + Math.random() * H * .65,
        r: star ? Math.random() * 1.1 + .3 : Math.random() * 1.6 + 1, ph: Math.random() * 6.28, sp: Math.random() * .03 + .01,
        vx: star ? 0 : (Math.random() - .5) * .35, vy: star ? 0 : (Math.random() - .5) * .25, c: star ? "#fff1dc" : FIRE[(Math.random() * 3) | 0] });
    }
  }

  function burst(x, y, { count = 26, colors = FIRE, speed = 5, gravity = .16, size = 3, shape = "dot", up = false } = {}) {
    const L = level(); if (L === "off") return; if (L === "calm") count = Math.ceil(count / 3);
    for (let i = 0; i < count; i++) {
      const a = up ? -Math.PI / 2 + (Math.random() - .5) * 1.5 : Math.random() * 6.28, v = speed * (.45 + Math.random() * .75);
      add({ x, y, vx: Math.cos(a) * v, vy: Math.sin(a) * v, g: gravity, life: 1, decay: .012 + Math.random() * .014,
        r: size * (.6 + Math.random() * .8), c: colors[(Math.random() * colors.length) | 0], shape, rot: Math.random() * 6.28, vr: (Math.random() - .5) * .3 });
    }
  }
  const center = (el) => { const r = el.getBoundingClientRect(); return [r.left + r.width / 2, r.top + r.height / 2, r]; };
  const confetti = (el) => { const [x, y] = center(el); burst(x, y, { count: 70, colors: PARTY, speed: 8, gravity: .22, size: 4, shape: "rect", up: true }); pop(el); };

  function shake(el = document.querySelector("body > div"), power = 6, ms = 380) {
    const L = level(); if (L === "off" || !el) return; if (L === "calm") power = Math.min(power, 2);
    const t0 = performance.now();
    const step = (t) => { const k = 1 - (t - t0) / ms; if (k <= 0) { el.style.translate = ""; el.style.rotate = ""; return; }
      const p = power * k * k; el.style.translate = `${(Math.random() - .5) * p * 2}px ${(Math.random() - .5) * p * 2}px`; el.style.rotate = `${(Math.random() - .5) * p * .1}deg`; requestAnimationFrame(step); };
    requestAnimationFrame(step);
  }
  function pop(el) {
    if (level() === "off" || !el.animate) return;
    el.animate([{ scale: 1 }, { scale: 1.16, rotate: "-3deg" }, { scale: .97, rotate: "2deg" }, { scale: 1, rotate: "0deg" }], { duration: 480, easing: "cubic-bezier(.2,1.6,.4,1)" });
  }
  const dust = (x, y, n = 6) => { for (let i = 0; i < n; i++) add({ x: x + (Math.random() - .5) * 30, y, vx: (Math.random() - .5) * 2.4, vy: -Math.random() * 1.6 - .3, g: .03, life: 1, decay: .02 + Math.random() * .015, r: 5 + Math.random() * 8, c: "rgba(190,160,120,.28)", shape: "dust", rot: 0, vr: 0 }); };

  function stampede() {
    shake(undefined, 5, 800);
    const L = level(); if (L === "off") return;
    const n = L === "wild" ? 9 : 3;
    for (let i = 0; i < n; i++) {
      const s = 46 + Math.random() * 34;
      herd.push({ x0: -120 - i * 70 - Math.random() * 60, x: -999, t0: null, y: H - 12 - Math.random() * 46, s, v: .45 + Math.random() * .2, ph: Math.random() * 6.28 });   // v in px per ms
    }
  }
  function snort(el) {
    const r = el.getBoundingClientRect(), L = level(); if (L === "off") return;
    const nx = r.left + r.width * .975, ny = r.top + r.height * .27;                    // the nostrils, in zubr.svg space
    for (let i = 0; i < (L === "wild" ? 14 : 5); i++) add({ x: nx, y: ny, vx: 1.2 + Math.random() * 2.2, vy: (Math.random() - .3) * 1.2, g: -.01, life: 1, decay: .018 + Math.random() * .01, r: 4 + Math.random() * 6, c: "rgba(255,241,220,.35)", shape: "dust", rot: 0, vr: 0 });
    el.animate && el.animate([{ translate: "0 0" }, { translate: "0 -10px", rotate: "-2deg" }, { translate: "0 2px" }, { translate: "0 0" }], { duration: 420, easing: "cubic-bezier(.3,1.5,.5,1)" });
    setTimeout(() => { shake(undefined, 4, 260); dust(r.left + r.width * .3, r.bottom - 4, 8); dust(r.left + r.width * .7, r.bottom - 4, 8); }, 300);
  }
  function countUp(el) {
    const to = parseFloat(el.dataset.count), suf = el.dataset.suffix || "";
    if (level() === "off") { el.textContent = to + suf; return; }
    const t0 = performance.now(), ms = 900;
    setTimeout(() => { el.textContent = to + suf; }, ms + 150);
    const step = (t) => { const k = Math.min(1, (t - t0) / ms); el.textContent = Math.round(to * (1 - Math.pow(1 - k, 3))) + suf; if (k < 1) requestAnimationFrame(step); else pop(el); };
    requestAnimationFrame(step);
  }

  let sparkClock = 0;
  function frame(t) {
    ctx.clearRect(0, 0, W, H);
    for (const f of flies) {
      f.ph += f.sp; f.x += f.vx + Math.sin(f.ph * .7) * .2; f.y += f.vy + Math.cos(f.ph * .5) * .15;
      if (f.x < -10) f.x = W + 10; if (f.x > W + 10) f.x = -10; if (f.y < H * .3 && !f.star) f.vy = Math.abs(f.vy); if (f.y > H + 10) f.y = H * .4;
      const glow = f.star ? .35 + Math.sin(f.ph) * .3 : Math.max(0, Math.sin(f.ph)) ** 3;
      ctx.globalAlpha = f.star ? glow : glow * .8;
      ctx.fillStyle = f.c; ctx.beginPath(); ctx.arc(f.x, f.y, f.r, 0, 6.28); ctx.fill();
      if (!f.star && glow > .2) { ctx.globalAlpha = glow * .15; ctx.beginPath(); ctx.arc(f.x, f.y, f.r * 5, 0, 6.28); ctx.fill(); }
    }
    if (level() !== "off" && !document.hidden && t - sparkClock > (level() === "wild" ? 420 : 1200)) {
      sparkClock = t;
      document.querySelectorAll("[data-spark]:not([data-state=\"idle\"])").forEach((el) => { if (Math.random() < .35) return; const r = el.getBoundingClientRect(); if (r.bottom < 0 || r.top > H || !r.width) return;
        add({ x: r.left + r.width / 2 + (Math.random() - .5) * r.width * .6, y: r.top + r.height / 2, vx: (Math.random() - .5) * .6, vy: -Math.random() * 1.2 - .5, g: -.005, life: 1, decay: .02 + Math.random() * .015, r: .9 + Math.random() * .9, c: FIRE[(Math.random() * 2) | 0], shape: "dot", rot: 0, vr: 0 }); });
    }
    for (let i = herd.length - 1; i >= 0; i--) {
      const b = herd[i]; if (b.t0 === null) b.t0 = t; b.x = b.x0 + (t - b.t0) * b.v; b.ph = (t - b.t0) / 36;
      if (b.x > W + 150) { herd.splice(i, 1); continue; }
      const hop = Math.abs(Math.sin(b.ph)) * b.s * .12;
      ctx.globalAlpha = .95; if (zubr.complete) ctx.drawImage(zubr, b.x, b.y - b.s * .77 - hop, b.s, b.s * .77);
      if (Math.random() < .5) dust(b.x + b.s * .2, b.y, 1);
    }
    for (let i = parts.length - 1; i >= 0; i--) {
      const p = parts[i]; p.vy += p.g; p.vx *= .985; p.x += p.vx; p.y += p.vy; p.rot += p.vr; p.life -= p.decay;
      if (p.life <= 0) { parts.splice(i, 1); continue; }
      ctx.globalAlpha = Math.max(0, p.life); ctx.fillStyle = p.c;
      if (p.shape === "rect") { ctx.save(); ctx.translate(p.x, p.y); ctx.rotate(p.rot); ctx.fillRect(-p.r, -p.r * .45, p.r * 2, p.r * .9); ctx.restore(); }
      else { ctx.beginPath(); ctx.arc(p.x, p.y, p.shape === "dust" ? p.r * (1.6 - p.life * .6) : p.r, 0, 6.28); ctx.fill(); }
    }
    ctx.globalAlpha = 1;
    requestAnimationFrame(frame);
  }

  function wire() {
    document.addEventListener("click", (e) => {
      const go = e.target.closest("[data-send]");
      if (go) { const [x, y] = center(go); burst(x, y, { count: 30, speed: 6 }); shake(undefined, 3, 220); pop(go); }
      const mode = e.target.closest("[data-mode]");
      if (mode) {
        mode.parentElement.querySelectorAll("[data-mode]").forEach((b) => { const on = b === mode; b.setAttribute("aria-pressed", String(on)); b.classList.toggle("on", on); });
        document.querySelectorAll("[data-mode-label]").forEach((l) => (l.textContent = mode.dataset.modeName || mode.textContent));
        mode.dataset.mode === "run" ? stampede() : pop(mode);
      }
      const king = e.target.closest("[data-king]"); if (king) snort(king);
      const cel = e.target.closest("[data-celebrate]"); if (cel) confetti(cel);
      const fail = e.target.closest("[data-fail]"); if (fail) shake(fail.closest("[data-card]") || fail, 7, 420);
      const lvl = e.target.closest("[data-juice-level]");
      if (lvl) { localStorage.setItem("bydlak-juice", lvl.dataset.juiceLevel); seed(); document.querySelectorAll("[data-juice-level]").forEach((b) => b.setAttribute("aria-pressed", String(b === lvl))); if (lvl.dataset.juiceLevel === "wild") stampede(); }
    });
    const io = new IntersectionObserver((es) => es.forEach((en) => {
      if (!en.isIntersecting) return; io.unobserve(en.target); const el = en.target;
      if (el.hasAttribute("data-count")) countUp(el);
      if (el.dataset.celebrate === "auto") setTimeout(() => confetti(el), 600);
      if (el.dataset.fail === "auto") setTimeout(() => shake(el.closest("[data-card]") || el, 6, 420), 700);
    }), { threshold: .6 });
    document.querySelectorAll("[data-count], [data-celebrate='auto'], [data-fail='auto']").forEach((el) => io.observe(el));
    document.querySelectorAll("[data-juice-level]").forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.juiceLevel === level())));
  }

  function start() {
    readTheme(); resize(); seed(); document.body.appendChild(canvas);
    addEventListener("resize", () => { resize(); seed(); });
    wire(); requestAnimationFrame(frame);
  }
  function refresh() { parts.length = 0; herd.length = 0; seed(); }   // after Focus mode or the juice level changes
  window.bydlakWild = { refresh, dust, herd, zubr, readTheme, burst, confetti, shake, pop, stampede, snort, level };
  document.readyState === "loading" ? document.addEventListener("DOMContentLoaded", start) : start();
})();
