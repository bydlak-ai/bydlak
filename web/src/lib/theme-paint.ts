import { WILD_THEMES, themeById, type Theme } from "./themes.ts";

const STORAGE_KEY = "bydlak.theme";

export function resolveTheme(id: string | null): Theme {
  return (id === null ? undefined : themeById(id)) ?? WILD_THEMES[0];
}

export function readTheme(): Theme {
  try {
    return resolveTheme(localStorage.getItem(STORAGE_KEY));
  } catch {
    return resolveTheme(null);
  }
}

export function saveTheme(theme: Theme): void {
  try {
    localStorage.setItem(STORAGE_KEY, theme.id);
  } catch {
    // The active theme still applies when storage is unavailable.
  }
}

export function paintTheme(theme: Theme): void {
  const root = document.documentElement;
  root.dataset.theme = theme.id;
  root.dataset.themeFamily = theme.wild ? "wild" : "classic";
  for (const [token, value] of Object.entries(theme.colors)) {
    root.style.setProperty(`--color-${token}`, value);
  }
  for (const token of Object.keys(WILD_THEMES[0].wild) as (keyof NonNullable<Theme["wild"]>)[]) {
    if (theme.wild) root.style.setProperty(`--${token}`, theme.wild[token]);
    else root.style.removeProperty(`--${token}`);
  }
  root.style.backgroundColor = theme.colors.canvas;
  root.style.colorScheme = theme.dark ? "dark" : "light";
  document.querySelector('meta[name="theme-color"]')?.setAttribute("content", theme.colors.bar);
}
