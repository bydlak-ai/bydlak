import { useSyncExternalStore } from "react";

/* ------------------------------------------------------------------ */
/* Settings store — the same tiny external-store shape as theme.ts, so  */
/* any component can read or flip a preference. The whole object        */
/* persists as one JSON blob in localStorage and unknown/missing keys   */
/* fall back to defaults, so the shape can grow without migrations.     */
/* ------------------------------------------------------------------ */

const STORAGE_KEY = "bydlak.settings";

export interface Settings {
  /** Fire a system notification when an agent finishes while unfocused. */
  systemNotifications: boolean;
  /** Play a sound for chat completions and background notices. */
  completionSound: boolean;
  /** Read the agent's final reply aloud when it finishes responding. */
  speakResponses: boolean;
  lanternGlow: boolean;
  displayHeadings: boolean;
  density: "comfortable" | "compact";
  codeSize: 12 | 13 | 14;
}

const DEFAULTS: Settings = {
  systemNotifications: false,
  completionSound: false,
  speakResponses: false,
  lanternGlow: true,
  displayHeadings: true,
  density: "comfortable",
  codeSize: 13,
};

function load(): Settings {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return DEFAULTS;
    const saved = JSON.parse(raw) as Partial<Settings> | null;
    return {
      systemNotifications: saved?.systemNotifications === true,
      completionSound: saved?.completionSound === true,
      speakResponses: saved?.speakResponses === true,
      lanternGlow: saved?.lanternGlow !== false,
      displayHeadings: saved?.displayHeadings !== false,
      density: saved?.density === "compact" ? "compact" : "comfortable",
      codeSize: saved?.codeSize === 12 || saved?.codeSize === 14 ? saved.codeSize : 13,
    };
  } catch {
    return DEFAULTS;
  }
}

let current: Settings = load();
const listeners = new Set<() => void>();

export function applyDisplayPreferences(): void {
  const root = document.documentElement;
  root.toggleAttribute("data-no-glow", !current.lanternGlow);
  root.toggleAttribute("data-no-display-headings", !current.displayHeadings);
  root.dataset.density = current.density;
  root.style.setProperty("--bydlak-code-size", `${current.codeSize}px`);
}

/** Non-reactive read, for event handlers and one-shot effects. */
export function getSettings(): Settings {
  return current;
}

export function setSetting<K extends keyof Settings>(
  key: K,
  value: Settings[K],
): void {
  current = { ...current, [key]: value };
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(current));
  } catch {
    // Ignore storage failures (private mode, quota) — the setting still applies.
  }
  applyDisplayPreferences();
  listeners.forEach((fn) => fn());
}

function subscribe(fn: () => void): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

function getSnapshot(): Settings {
  return current;
}

/** Reactive accessor for the settings. */
export function useSettings(): Settings {
  return useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
}
