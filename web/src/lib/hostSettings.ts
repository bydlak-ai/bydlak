import { useSyncExternalStore } from "react";
import { fetchHostSettings, saveHostSettings, type HostSettings, type JuiceLevel } from "./api.ts";

const MIRROR_KEY = "bydlak.motion";
const REDUCED_MOTION = "(prefers-reduced-motion: reduce)";

type EditableSettings = Pick<HostSettings, "focus" | "juice" | "default_model" | "subagent_model" | "code_intel">;

function motionFrom(saved: Pick<HostSettings, "focus" | "juice"> | null) {
  return {
    focus: saved?.focus === true,
    juice: saved?.juice === "off" || saved?.juice === "calm" ? saved.juice : "wild" as const,
  };
}

function readMirror(): ReturnType<typeof motionFrom> {
  try {
    return motionFrom(JSON.parse(localStorage.getItem(MIRROR_KEY) ?? "null"));
  } catch {
    return motionFrom(null);
  }
}

const listeners = new Set<() => void>();
let current = {
  host: null as HostSettings | null,
  ...motionFrom(null),
  reducedMotion: false,
  effectiveJuice: "wild" as JuiceLevel,
  saving: false,
  saveError: false,
};

function apply(next: Partial<typeof current>) {
  current = { ...current, ...next };
  current.effectiveJuice = current.focus || current.reducedMotion ? "off" : current.juice;
  const root = document.documentElement;
  root.toggleAttribute("data-focus", current.focus);
  root.dataset.juice = current.effectiveJuice;
  listeners.forEach((listener) => listener());
}

function acceptHost(host: HostSettings) {
  const motion = motionFrom(host);
  try {
    localStorage.setItem(MIRROR_KEY, JSON.stringify(motion));
  } catch {
    // The host save and live preferences do not depend on browser storage.
  }
  apply({ host, ...motion });
}

let initialization: Promise<void> | undefined;
export function initHostSettings(): Promise<void> {
  if (initialization) return initialization;
  const media = window.matchMedia?.(REDUCED_MOTION);
  apply({ ...readMirror(), reducedMotion: media?.matches ?? false });
  media?.addEventListener("change", (event) => apply({ reducedMotion: event.matches }));
  initialization = fetchHostSettings().then(acceptHost, () => undefined);
  return initialization;
}

export async function updateHostSettings(patch: EditableSettings): Promise<void> {
  if (!current.host || current.saving) return;
  const previous = current.host;
  const optimistic = { ...previous, ...patch };
  apply({ host: optimistic, ...motionFrom(optimistic), saving: true, saveError: false });
  try {
    // Base a whole-object PUT on current host settings, not a stale panel snapshot.
    const fresh = await fetchHostSettings();
    const next = { ...fresh, ...patch };
    // code_intel is one object of independent switches: a patch to one of
    // them keeps the others as saved.
    if (patch.code_intel) next.code_intel = { ...fresh.code_intel, ...patch.code_intel };
    await saveHostSettings(next);
    acceptHost(next);
  } catch {
    const saved = await fetchHostSettings().catch(() => previous);
    acceptHost(saved);
    apply({ saveError: true });
  } finally {
    apply({ saving: false });
  }
}

export function getHostPreferences() {
  return current;
}

export function subscribeHostPreferences(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useHostPreferences() {
  return useSyncExternalStore(subscribeHostPreferences, getHostPreferences, getHostPreferences);
}
