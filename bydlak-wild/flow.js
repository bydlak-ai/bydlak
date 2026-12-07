/* bydlak wild: how you move around. Tabs open, menus pop, a new session becomes a session.
   Page-to-page motion uses cross-document View Transitions (Chrome 126+, served over http).
   Opened from file:// or in an older browser, every link still works, just without the glide. */
(() => {
  const REDUCED = matchMedia("(prefers-reduced-motion: reduce)").matches;
  const calm = () => REDUCED || (window.bydlakWild && bydlakWild.level() === "off");
  const keepTheme = (href) => {                       // carry ?theme= between screens
    const t = new URLSearchParams(location.search).get("theme");
    if (!t || !href || href.startsWith("#") || /theme=/.test(href)) return href;
    return href + (href.includes("?") ? "&" : "?") + "theme=" + t;
  };
  const go = (href) => { location.href = keepTheme(href); };
  const wait = (ms) => new Promise((r) => setTimeout(r, calm() ? 0 : ms));

  /* ---------- + menu ---------- */
  const ICON = {
    agent: '<path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/>',
    term: '<path d="M4 17l6-5-6-5M12 19h8"/>',
    files: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>',
    web: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/>',
    blog: '<path d="M6 3h11a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6zM6 3v18M10 8h5M10 12h5"/>',
    right: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M12 4v16"/>',
    down: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 12h18"/>',
  };
  const item = (k, label, key, act) => `<button type="button" role="menuitem" data-act="${act}"><svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${ICON[k]}</svg><span>${label}</span>${key ? `<kbd>${key}</kbd>` : ""}</button>`;
  let menu = null;
  function closeMenu() {
    if (!menu) return; const m = menu; menu = null;
    m.classList.add("out"); setTimeout(() => m.remove(), calm() ? 0 : 140);
    document.querySelector("[data-plus]")?.setAttribute("aria-expanded", "false");
  }
  function openMenu(btn) {
    if (menu) return closeMenu();
    menu = document.createElement("div");
    menu.className = "plus-menu"; menu.setAttribute("role", "menu"); menu.setAttribute("aria-label", "Open something new");
    menu.innerHTML = item("agent", "New agent", "⌘N", "agent") + item("term", "Terminal", "⌘J", "workbench") + item("files", "Files", "", "workbench")
      + item("web", "Browser", "", "workbench") + item("blog", "Blog", "", "none") + '<hr>' + item("right", "Split right", "⌘\\", "none") + item("down", "Split down", "", "none");
    const r = btn.getBoundingClientRect();
    menu.style.left = Math.min(r.left, innerWidth - 250) + "px"; menu.style.top = r.bottom + 4 + "px";
    document.body.appendChild(menu); btn.setAttribute("aria-expanded", "true");
    menu.querySelector("button").focus({ preventScroll: true });
    menu.addEventListener("click", (e) => {
      const b = e.target.closest("[data-act]"); if (!b) return;
      closeMenu();
      if (b.dataset.act === "agent") newTab("new-session.html");
      else if (b.dataset.act === "workbench") newTab("workbench.html", b.textContent.replace(/⌘.*/, "").trim());
    });
  }

  /* ---------- a tab slides in, then the screen follows ---------- */
  async function newTab(href, label = "New session") {
    const plus = document.querySelector("[data-plus]");
    if (!plus) return go(href);
    document.querySelectorAll('[data-vt="tab"]').forEach((t) => t.removeAttribute("data-vt"));   // the old active tab lets go of the name
    const tab = document.createElement("span");
    tab.className = "tab-new"; tab.dataset.vt = "tab";
    tab.innerHTML = `<span class="draft-dot"></span>${label}`;
    plus.before(tab);
    await wait(380);
    go(href);
  }

  // note: the original screens set display inline, so hiding uses style.display, not the hidden attribute
  /* ---------- the slash list: only while typing a command, filtered as you type ---------- */
  const list = () => document.querySelector('[role="listbox"][aria-label="Commands"]');
  function setList(open) {
    const l = list(); if (!l || (l.dataset.open === "1") === open) return;
    l.dataset.open = open ? "1" : "0";
    if (calm()) { l.style.display = open ? "" : "none"; return; }
    if (open) l.style.display = "";
    const h = l.scrollHeight;
    l.style.overflow = "hidden";
    const a = l.animate(open
      ? [{ height: "0px", opacity: 0, marginTop: "0px", marginBottom: "0px" }, { height: h + "px", opacity: 1 }]
      : [{ height: h + "px", opacity: 1 }, { height: "0px", opacity: 0, marginTop: "0px", marginBottom: "0px", paddingTop: "0px", paddingBottom: "0px" }],
      { duration: open ? 260 : 200, easing: "cubic-bezier(.2,1,.4,1)" });
    a.onfinish = () => { l.style.overflow = ""; if (!open) l.style.display = "none"; };
  }
  function filterList(v) {
    const l = list(), ask = document.getElementById("ask"); if (!l) return;
    if (ask) ask.classList.toggle("is-command", v.startsWith("/"));      // commands read as amber mono, prose as prose
    if (!v.startsWith("/")) return setList(false);
    const q = v.slice(1).toLowerCase(); let shown = 0, first = null;
    l.querySelectorAll('[role="option"]').forEach((o) => {
      const name = o.querySelector("code").textContent.replace("/", "").trim().toLowerCase();
      const hit = name.startsWith(q) || (q.length > 1 && name.includes(q));
      o.style.display = hit ? "" : "none"; o.setAttribute("aria-selected", "false"); if (hit) { shown++; first = first || o; }
    });
    if (first) first.setAttribute("aria-selected", "true");
    l.querySelectorAll('[role="option"]').forEach((o) => { o.style.background = o === first ? "var(--selected)" : ""; });
    setList(shown > 0);
  }

  /* ---------- new session → session: the composer drops to where it lives in a session ---------- */
  async function launch() {
    const main = document.querySelector("main");
    if (!main || main.dataset.leaving) return; main.dataset.leaving = "1";
    setList(false);
    const king = document.querySelector("[data-king]");
    if (king && !calm()) {
      const r = king.getBoundingClientRect();
      const charge = [{ translate: "0 0" }, { translate: "-16px 3px", rotate: "3deg", offset: .22 }, { translate: "40px -6px", rotate: "-3deg", offset: .4 }, { translate: "1000px -12px", rotate: "-4deg" }];
      king.animate(charge, { duration: 640, easing: "ease-in", fill: "forwards" });
      document.querySelector(".crown")?.animate(charge.map((k, i) => (i === 3 ? { ...k, translate: "980px -40px", rotate: "30deg" } : k)), { duration: 640, easing: "ease-in", fill: "forwards" });
      for (let i = 0; i < 6; i++) setTimeout(() => window.bydlakWild?.dust(r.left + 60 + i * 70, r.bottom - 4, 6), 140 + i * 50);
    }
    // everything except the composer and the forest steps aside, in place: nothing reflows
    const comp = document.querySelector('[data-vt="composer"]');
    main.querySelectorAll(":scope > div > *").forEach((el, i) => {
      if (el === comp || el.classList.contains("king-wrap")) return;
      el.animate([{ opacity: 1 }, { opacity: 0, translate: "0 -12px" }], { duration: 260, delay: 40 * i, easing: "ease-in", fill: "forwards" });
    });
    document.querySelector(".king-wrap .stamp")?.animate([{ opacity: 1 }, { opacity: 0 }], { duration: 200, fill: "forwards" });
    await wait(calm() ? 0 : 230);                    // let the list fold first, then measure
    if (comp && !calm()) {
      const mr = main.getBoundingClientRect(), cr = comp.getBoundingClientRect();
      const dy = Math.max(0, mr.bottom - 18 - cr.bottom);
      comp.animate([{ translate: "0 0" }, { translate: `0 ${dy}px` }], { duration: 420, easing: "cubic-bezier(.5,0,.2,1)", fill: "forwards" });
    }
    await wait(440);
    go("session.html");
  }

  /* ---------- dropdowns: model pickers (any button ending in a ▾ chevron) ---------- */
  const MODELS = [                                    // sample data, as in the original screens; the app lists configured providers
    { group: "openai", id: "gpt-6.2-astra", note: "200k" },
    { group: "openai", id: "gpt-6.2-sol", note: "200k" },
  ];
  let dd = null;
  function closeDrop() {
    if (!dd) return; const { el, btn } = dd; dd = null;
    btn.setAttribute("aria-expanded", "false");
    el.classList.add("out"); setTimeout(() => el.remove(), calm() ? 0 : 140);
  }
  function openDrop(btn) {
    if (dd) { const same = dd.btn === btn; closeDrop(); if (same) return; }
    const label = btn.textContent.replace(/\s+/g, " ").trim();
    const withDefault = /launch default|Default model/.test(btn.closest("div")?.textContent || "");
    const rows = (withDefault ? [{ group: "", id: "launch default", note: "follows the launch environment" }] : []).concat(MODELS);
    const el = document.createElement("div");
    el.className = "drop"; el.setAttribute("role", "listbox"); el.setAttribute("aria-label", "Model");
    let last = null;
    el.innerHTML = rows.map((m) => {
      const head = m.group && m.group !== last ? `<div class="drop-head">${m.group}</div>` : ""; last = m.group;
      const full = m.group ? `${m.group} / ${m.id}` : m.id, on = label.replace(/\s/g, "") === full.replace(/\s/g, "");
      return `${head}<button type="button" role="option" aria-selected="${on}" data-value="${full}"><span class="tick">${on ? "✓" : ""}</span><code>${m.id}</code><span class="note">${m.note}</span></button>`;
    }).join("") + `<a class="drop-foot" href="settings-general.html">Providers and keys in Settings →</a>`;
    const r = btn.getBoundingClientRect();
    document.body.appendChild(el);
    const up = r.bottom + el.offsetHeight + 8 > innerHeight;           // open upwards near the bottom (the composer)
    el.style.left = Math.min(r.left, innerWidth - el.offsetWidth - 8) + "px";
    el.style.top = (up ? r.top - el.offsetHeight - 6 : r.bottom + 6) + "px";
    el.style.transformOrigin = up ? "20px 100%" : "20px 0";
    if (up) el.classList.add("up");
    btn.setAttribute("aria-expanded", "true");
    dd = { el, btn };
    (el.querySelector('[aria-selected="true"]') || el.querySelector("button")).focus({ preventScroll: true });
    el.addEventListener("click", (e) => {
      const o = e.target.closest("[data-value]"); if (!o) return;
      const v = o.dataset.value, i = v.indexOf(" / ");
      const chev = btn.querySelector("svg:last-of-type")?.outerHTML || "";
      btn.innerHTML = (i > 0 ? `<span style="color: var(--muted)">${v.slice(0, i)} /</span>${v.slice(i + 3)}` : v) + chev;
      closeDrop(); window.bydlakWild?.pop(btn); btn.focus({ preventScroll: true });
    });
  }

  /* ---------- Focus mode ---------- */
  function setFocus(on) {
    const h = document.documentElement;
    on ? h.setAttribute("data-focus", "") : h.removeAttribute("data-focus");
    localStorage.setItem("bydlak-focus", on ? "1" : "0");
    document.querySelectorAll('[data-setting="focus"]').forEach((s) => s.setAttribute("aria-checked", String(on)));
    focusChip(); window.bydlakWild?.refresh();
  }
  function focusChip() {
    const bar = document.querySelector("footer"); if (!bar) return;
    let chip = bar.querySelector(".focus-chip");
    const on = document.documentElement.hasAttribute("data-focus");
    if (!on) { chip?.remove(); return; }
    if (chip) return;
    chip = document.createElement("button"); chip.type = "button"; chip.className = "focus-chip";
    chip.title = "Focus mode is on: decorative motion is off. Click to turn it off."; chip.textContent = "focus";
    chip.addEventListener("click", () => setFocus(false));
    const ver = [...bar.children].find((c) => /bydlak v/.test(c.textContent));
    ver ? ver.before(chip) : bar.appendChild(chip);
  }

  /* ---------- wiring ---------- */
  function wire() {
    document.querySelectorAll('[data-setting="focus"]').forEach((s) => s.setAttribute("aria-checked", String(document.documentElement.hasAttribute("data-focus"))));
    focusChip();
    document.querySelectorAll('button[type="button"]').forEach((b) => {
      if (b.querySelector('path[d="M6 9l6 6 6-6"]')) { b.dataset.dropdown = ""; b.setAttribute("aria-haspopup", "listbox"); b.setAttribute("aria-expanded", "false"); }
    });
    const plus = document.querySelector('header [aria-label="Open something new"]');
    if (plus) { plus.dataset.plus = ""; plus.setAttribute("aria-haspopup", "menu"); plus.setAttribute("aria-expanded", "false"); }
    document.addEventListener("click", (e) => {
      if (e.target.closest("[data-plus]")) { e.preventDefault(); openMenu(e.target.closest("[data-plus]")); return; }
      if (menu && !e.target.closest(".plus-menu")) closeMenu();
      const sw = e.target.closest('[role="switch"]');
      if (sw) {
        const on = sw.getAttribute("aria-checked") !== "true";
        if (sw.dataset.setting === "focus") setFocus(on); else sw.setAttribute("aria-checked", String(on));
        return;
      }
      const opt = e.target.closest('[role="listbox"][aria-label="Commands"] [role="option"]');
      const ask = document.getElementById("ask");
      if (opt && ask) { ask.value = opt.querySelector("code").textContent.trim() + " "; ask.focus(); setList(false); return; }
      const ddb = e.target.closest("[data-dropdown]");
      if (ddb) { openDrop(ddb); return; }
      if (dd && !e.target.closest(".drop")) closeDrop();
      const ns = e.target.closest('aside [aria-label="New session"]');
      if (ns) { e.preventDefault(); newTab("new-session.html"); return; }
      if (e.target.closest("[data-send]") && document.querySelector("[data-king]")) { launch(); return; }
      const a = e.target.closest("a[href]");          // keep the theme when moving between screens
      if (a && !e.defaultPrevented && /\.html/.test(a.getAttribute("href"))) { e.preventDefault(); go(a.getAttribute("href")); }
    });
    document.addEventListener("keydown", (e) => {
      if (e.key === "Escape") { closeMenu(); if (dd) { const b = dd.btn; closeDrop(); b.focus(); } }
      if (dd && (e.key === "ArrowDown" || e.key === "ArrowUp")) {
        const items = [...dd.el.querySelectorAll("button")], i = items.indexOf(document.activeElement);
        items[(i + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length].focus(); e.preventDefault();
      }
      if (e.key === "Enter" && e.target.id === "ask" && document.querySelector("[data-king]")) { e.preventDefault(); launch(); }
      if (menu && (e.key === "ArrowDown" || e.key === "ArrowUp")) {
        const items = [...menu.querySelectorAll("button")], i = items.indexOf(document.activeElement);
        items[(i + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length].focus(); e.preventDefault();
      }
    });
    const ask = document.getElementById("ask");        // the New session prompt is typeable
    if (ask && ask.readOnly) {
      ask.readOnly = false; ask.style.width = "100%";
      ask.nextElementSibling?.classList.contains("caret") && ask.nextElementSibling.remove();
      ask.placeholder = "Describe the job, or / for commands";
      ask.addEventListener("input", () => filterList(ask.value));
      list()?.setAttribute("data-open", "1"); ask.classList.add("is-command");
    }
  }
  document.readyState === "loading" ? document.addEventListener("DOMContentLoaded", wire) : wire();
})();
