import { useEffect, useId, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { ArrowUp, Check, Palette } from "lucide-react";

import { setTheme, useTheme } from "@/lib/theme";
import { CLASSIC_THEMES, DEFAULT_THEME_ID, THEMES, WILD_THEMES, type Theme } from "@/lib/themes";
import "./theme-picker.css";
import { Tooltip } from "./Tooltip";

const WILD_DESCRIPTIONS: Record<string, string> = {
  lantern: "The site, at night. Default.",
  moss: "Lichen and lamplight.",
  ember: "Hotter, for 3 a.m.",
  fog: "Cold dawn, teal first.",
  birch: "Daylight on parchment.",
};

export function ThemeSwatch({ theme }: { theme: Theme }) {
  const { canvas, text, accent } = theme.colors;
  return (
    <span className="theme-swatch" aria-hidden="true">
      {[canvas, text, accent].map((color, i) => <span key={i} style={{ backgroundColor: color }} />)}
    </span>
  );
}

function ThemeMiniature({ theme }: { theme: (typeof WILD_THEMES)[number] }) {
  const { canvas, card, line, text, muted, accent } = theme.colors;
  const colors = { "--mini-canvas": canvas, "--mini-card": card, "--mini-line": line,
    "--mini-text": text, "--mini-muted": muted, "--mini-accent": accent,
    "--mini-secondary": theme.wild["accent-2"] } as CSSProperties;
  return <span className="theme-miniature" style={colors} aria-hidden="true">
    <span /><span><i /><i /><i /><i /></span>
  </span>;
}

export function AppearanceThemes({ heading, query, display }: { heading?: ReactNode; query: string; display?: ReactNode }) {
  const active = useTheme();
  const matches = (theme: Theme, group: string) =>
    [theme.name, WILD_DESCRIPTIONS[theme.id] ?? "", group, "appearance color theme palette"].some((text) => text.toLowerCase().includes(query));
  const wild = WILD_THEMES.filter((theme) => matches(theme, "bydlak themes"));
  const classic = CLASSIC_THEMES.filter((theme) => matches(theme, "classic editor themes"));
  if (!wild.length && !classic.length && !display) return null;

  return (
    <div className="appearance-layout">
      {heading}
      <div className="appearance-options settings-stack">
        {wild.length > 0 && <section className="settings-section">
          <h2>bydlak themes</h2>
          <div className="theme-cards" role="group" aria-label="bydlak themes">
            {wild.map((theme) => (
              <button key={theme.id} type="button" className="theme-card" aria-pressed={theme.id === active.id} onClick={() => setTheme(theme.id)}>
                <ThemeMiniature theme={theme} />
                <strong>{theme.name}</strong>
                <span>{WILD_DESCRIPTIONS[theme.id]}</span>
              </button>
            ))}
          </div>
        </section>}
        {classic.length > 0 && <section className="settings-section">
          <div className="theme-section-title">
            <h2>Classic editor themes</h2>
            <p>Recolor surfaces and syntax. Brackets and type stay bydlak.</p>
          </div>
          <div className="theme-chips" role="group" aria-label="Classic editor themes">
            {classic.map((theme) => (
              <button key={theme.id} type="button" className="theme-chip" aria-pressed={theme.id === active.id} onClick={() => setTheme(theme.id)}>
                <ThemeSwatch theme={theme} /> {theme.name}
              </button>
            ))}
          </div>
        </section>}
        {display}
      </div>
      <ThemePreview theme={active} />
    </div>
  );
}

function ThemePreview({ theme }: { theme: Theme }) {
  const previewColors = theme.wild ? undefined : {
    "--preview-card": "color-mix(in srgb, var(--color-canvas), var(--color-text) 6%)",
    "--preview-line": "color-mix(in srgb, var(--color-canvas), var(--color-text) 16%)",
    "--preview-muted": "color-mix(in srgb, var(--color-text), var(--color-canvas) 35%)",
  } as CSSProperties;
  return (
    <aside className="theme-preview" aria-label="Theme preview" style={previewColors}>
      <div className="theme-preview-label"><span className="wild-heading">Preview</span>
        <span role="status">{theme.name}{theme.id === DEFAULT_THEME_ID && " · default"}</span>
      </div>
      <div className="theme-preview-body">
        <div className="theme-preview-label">
          <svg width="18" height="18" aria-hidden="true"><use href="#bydlak-mark" /></svg>
          <strong>bydlak</strong><span>Sample session</span>
        </div>
        <div className="theme-preview-report">
          <div><span className="wild-badge" data-state="passed">✓ Passed</span> <strong>R5 · Context headroom</strong></div>
          <p>10/10 frontend tests, no live provider calls.</p>
          <code><span>go</span> test -count=<span>1</span> ./...</code>
        </div>
        <div className="theme-preview-composer brackets" aria-hidden="true">
          <span>Ask, plan, or steer…</span><span><ArrowUp size={14} /></span>
        </div>
      </div>
      <p>Theme applies across the workspace, including the terminal and themed canvas panels.</p>
    </aside>
  );
}

export function ThemePicker() {
  const active = useTheme();
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const listId = useId();
  const close = () => {
    setOpen(false);
    triggerRef.current?.focus();
  };

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [open]);

  return (
    <div ref={rootRef} className="relative" onKeyDown={(event) => {
      if (open && event.key === "Escape") {
        event.stopPropagation();
        close();
      }
    }} onBlur={(event) => {
      if (!event.currentTarget.contains(event.relatedTarget)) setOpen(false);
    }}>
      <Tooltip label="Theme">
        <button
          type="button"
          ref={triggerRef}
          aria-label="Theme"
          aria-expanded={open}
          aria-controls={open ? listId : undefined}
          onClick={() => setOpen((v) => !v)}
          className={`flex size-[34px] cursor-pointer items-center justify-center rounded-md transition-colors hover:bg-hover ${
            open ? "bg-hover text-text" : "text-muted hover:text-text"
          }`}
        >
          <Palette size={13} />
        </button>
      </Tooltip>

      {open && (
        <div id={listId} role="group" aria-label="Quick themes" className="theme-quick-list">
          {THEMES.map((theme) => (
            <button
              key={theme.id}
              type="button"
              aria-pressed={theme.id === active.id}
              onClick={() => {
                setTheme(theme.id);
                close();
              }}
              className="flex w-full cursor-pointer items-center gap-2.5 px-3 py-1.5 text-left text-[12.5px] text-text transition-colors hover:bg-hover"
            >
              <ThemeSwatch theme={theme} />
              <span className="min-w-0 flex-1 truncate">{theme.name}</span>
              {theme.id === active.id && (
                <Check size={13} className="shrink-0 text-accent" />
              )}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
