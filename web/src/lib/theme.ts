import { useSyncExternalStore } from "react";

import sprite from "../assets/bydlak-sprite.svg?raw";
import { paintTheme, readTheme, resolveTheme, saveTheme } from "./theme-paint";
import type { Theme } from "./themes";

let current = readTheme();
const listeners = new Set<() => void>();

export function initTheme(): void {
  paintTheme(current);
  if (!document.getElementById("bydlak-sprite")) {
    document.body.insertAdjacentHTML("afterbegin", sprite);
  }
}

export function setTheme(id: string): void {
  current = resolveTheme(id);
  paintTheme(current);
  saveTheme(current);
  listeners.forEach((fn) => fn());
}

function subscribe(fn: () => void): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

function getSnapshot(): Theme {
  return current;
}

/** Reactive accessor for the active theme. */
export function useTheme(): Theme {
  return useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
}
