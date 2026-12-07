import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import {
  Activity, AppWindow, Clock, Columns2, FolderTree, Globe, ListTree, Loader2,
  MessageSquare, NotebookPen, Orbit, Plus, Rows2, Settings, SquareTerminal, X,
} from "lucide-react";
import type { SplitDir } from "../lib/layout";

export interface TabInfo {
  key: number;
  title: string | null;
  busy: boolean;
  kind?: "chat" | "surface" | "run" | "terminal" | "activity" | "history" | "settings" | "plan";
  draft?: boolean;
}

export type NewTabKind = "chat" | "terminal" | "files" | "browser" | "blog";

export interface TabDrag {
  onStart: (key: number) => void;
  onDropTab: (key: number, before: boolean) => void;
  onEnd: () => void;
  onDropStrip: () => void;
}

const TAB_MIME = "application/x-bydlak-tab";
const isTool = (tab: TabInfo) => !!tab.kind && tab.kind !== "chat";
export const tabId = (key: number) => `workspace-tab-${key}`;
export const tabPanelId = (key: number) => `workspace-tabpanel-${key}`;
const tabLabel = (tab: TabInfo) => tab.title || "New session";

export function TabStrip({
  tabs, activeKey, label, canClose, onActivate, onClose, onRename, onNew, onSplit, onMove, drag,
}: {
  tabs: TabInfo[];
  activeKey: number;
  label: string;
  canClose: boolean;
  onActivate: (key: number, keyboard: boolean) => void;
  onClose: (key: number, keyboard: boolean) => void;
  onRename: (key: number, title: string) => void;
  onNew: (kind: NewTabKind) => void;
  onSplit?: (dir: SplitDir) => void;
  onMove: (from: number, to: number, before: boolean) => void;
  drag: TabDrag;
}) {
  const [indicator, setIndicator] = useState<{ key: number; before: boolean } | null>(null);
  const [draggingKey, setDraggingKey] = useState<number | null>(null);
  const [focusKey, setFocusKey] = useState(activeKey);
  const [editingKey, setEditingKey] = useState<number | null>(null);
  const ref = useRef<HTMLDivElement>(null);
  const ordered = [...tabs.filter((tab) => !isTool(tab)), ...tabs.filter(isTool)];
  const firstTool = ordered.findIndex(isTool);
  const roving = ordered.some((tab) => tab.key === focusKey) ? focusKey : activeKey;

  function clearDrag() {
    setIndicator(null);
    setDraggingKey(null);
  }

  useLayoutEffect(() => {
    if (!ref.current?.contains(document.activeElement)) setFocusKey(activeKey);
    const active = document.getElementById(tabId(activeKey));
    const list = ref.current;
    if (!active || !list) return;
    const tabRect = active.getBoundingClientRect();
    const listRect = list.getBoundingClientRect();
    if (tabRect.left < listRect.left) list.scrollLeft += tabRect.left - listRect.left;
    else if (tabRect.right > listRect.right) list.scrollLeft += tabRect.right - listRect.right;
  }, [activeKey]);

  function tabKeys(event: KeyboardEvent<HTMLButtonElement>, tab: TabInfo) {
    if (event.metaKey || event.ctrlKey || event.shiftKey) return;
    const index = ordered.indexOf(tab);
    const step = event.key === "ArrowLeft" ? -1 : 1;
    if (event.altKey) {
      if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
      const target = ordered[index + step];
      if (target && isTool(tab) === isTool(target)) {
        event.preventDefault();
        onMove(tab.key, target.key, step < 0);
        event.currentTarget.focus();
      }
      return;
    }
    let next: TabInfo | undefined;
    switch (event.key) {
      case "ArrowLeft": case "ArrowRight":
        next = ordered[(index + step + ordered.length) % ordered.length]; break;
      case "Home": next = ordered[0]; break;
      case "End": next = ordered.at(-1); break;
      case "Delete":
        if (canClose) { event.preventDefault(); onClose(tab.key, true); }
        return;
      case "F2":
        event.preventDefault(); setEditingKey(tab.key); return;
      default: return;
    }
    if (next) {
      event.preventDefault();
      document.getElementById(tabId(next.key))?.focus();
    }
  }

  return (
    <div className="shell-tab-strip relative flex h-9 select-none items-stretch bg-bar"
      onDragOver={(event) => {
        if (!event.dataTransfer.types.includes(TAB_MIME)) return;
        event.preventDefault(); event.dataTransfer.dropEffect = "move";
      }}
      onDragLeave={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setIndicator(null);
      }}
      onDrop={(event) => {
        if (!event.dataTransfer.types.includes(TAB_MIME)) return;
        event.preventDefault(); drag.onDropStrip(); clearDrag();
      }}>
      <div ref={ref} role="tablist" aria-label={label} className="flex min-w-0 shrink items-stretch overflow-x-auto"
        onBlur={(event) => {
          if (!event.currentTarget.contains(event.relatedTarget)) setFocusKey(activeKey);
        }}>
        {ordered.map((tab, index) => {
          const active = tab.key === activeKey;
          const drop = indicator?.key === tab.key ? (indicator.before ? "before" : "after") : undefined;
          const editing = editingKey === tab.key;
          const title = tabLabel(tab);
          const before = (event: React.DragEvent) => {
            const rect = event.currentTarget.getBoundingClientRect();
            return event.clientX < rect.left + rect.width / 2;
          };
          return (
            <div key={tab.key} role="presentation" data-drop={drop} draggable={!editing}
              className={`group flex min-w-[92px] max-w-[190px] items-stretch ${
                index > 0 && index === firstTool ? "shell-tab-group-start ms-1" : ""
              } ${active ? "shell-tab-active bg-canvas text-bright" : "text-muted hover:bg-hover hover:text-bright"}
              ${draggingKey === tab.key ? "opacity-40" : ""}
              ${!active && drop === "before" ? "shadow-[inset_2px_0_var(--color-bright)]" : ""}
              ${!active && drop === "after" ? "shadow-[inset_-2px_0_var(--color-bright)]" : ""}`}
              onDragStart={(event) => {
                event.dataTransfer.effectAllowed = "move";
                event.dataTransfer.setData(TAB_MIME, String(tab.key));
                setDraggingKey(tab.key); drag.onStart(tab.key);
              }}
              onDragOver={(event) => {
                if (!event.dataTransfer.types.includes(TAB_MIME)) return;
                setIndicator({ key: tab.key, before: before(event) });
              }}
              onDrop={(event) => {
                if (!event.dataTransfer.types.includes(TAB_MIME)) return;
                event.preventDefault(); event.stopPropagation();
                drag.onDropTab(tab.key, before(event)); clearDrag();
              }}
              onDragEnd={() => { drag.onEnd(); clearDrag(); }}>
              <button type="button" role="tab" id={tabId(tab.key)} aria-controls={tabPanelId(tab.key)} aria-selected={active}
                aria-label={`${title}${tab.busy ? ", live" : tab.draft ? ", draft" : ""}`} title={title}
                tabIndex={tab.key === roving ? 0 : -1}
                onClick={(event) => onActivate(tab.key, event.detail === 0)} onDoubleClick={() => setEditingKey(tab.key)}
                onFocus={() => setFocusKey(tab.key)} onKeyDown={(event) => tabKeys(event, tab)}
                className={`flex min-w-0 flex-1 cursor-pointer items-center gap-2 px-2.5 text-[14px] ${active ? "font-semibold" : ""} ${editing ? "sr-only" : ""}`}>
                <TabIcon tab={tab} /><span className="truncate">{title}</span>
              </button>
              {editing ? <TabRename title={tab.title} onFinish={(value, restoreFocus) => {
                if (value) onRename(tab.key, value);
                setEditingKey(null);
                if (restoreFocus) document.getElementById(tabId(tab.key))?.focus();
              }} /> : canClose && (
                <button type="button" aria-label={`Close ${title}`} title={`Close ${title}`}
                  onClick={(event) => onClose(tab.key, event.detail === 0)}
                  tabIndex={tab.key === roving ? 0 : -1}
                  className={`my-auto me-1 flex size-6 shrink-0 cursor-pointer items-center justify-center rounded hover:bg-hover ${
                    active ? "" : "opacity-0 group-hover:opacity-100 focus-visible:opacity-100 [@media(hover:none)]:opacity-100"
                  }`}><X size={13} aria-hidden="true" /></button>
              )}
            </div>
          );
        })}
      </div>
      <NewTabMenu onNew={onNew} onSplit={onSplit} />
    </div>
  );
}

const TOOL_ICONS = {
  surface: AppWindow, run: Orbit, terminal: SquareTerminal, activity: Activity,
  history: Clock, settings: Settings, plan: ListTree,
};

function TabIcon({ tab }: { tab: TabInfo }) {
  if (!tab.kind || tab.kind === "chat") {
    return <span className="shell-session-dot" aria-hidden="true" data-state={tab.busy ? "live" : tab.draft ? "draft" : "saved"} />;
  }
  const Icon = tab.busy ? Loader2 : TOOL_ICONS[tab.kind];
  return <Icon size={13} className={`shrink-0${tab.busy ? " motion-safe:animate-spin" : ""}`} aria-hidden="true" />;
}

function TabRename({ title, onFinish }: {
  title: string | null;
  onFinish: (value: string, restoreFocus: boolean) => void;
}) {
  const input = useRef<HTMLInputElement>(null);
  const finished = useRef(false);
  useLayoutEffect(() => { input.current?.focus(); input.current?.select(); }, []);
  function finish(value: string, restoreFocus: boolean) {
    if (finished.current) return;
    finished.current = true;
    onFinish(value.trim(), restoreFocus);
  }
  return <input ref={input} aria-label="Rename tab" defaultValue={title ?? ""}
    onBlur={(event) => finish(event.currentTarget.value, false)} onKeyDown={(event) => {
      if (event.key !== "Enter" && event.key !== "Escape") return;
      event.preventDefault(); event.stopPropagation();
      finish(event.key === "Escape" ? "" : event.currentTarget.value, true);
    }} className="min-w-0 flex-1 px-2 text-[14px] text-bright" />;
}

function NewTabMenu({ onNew, onSplit }: {
  onNew: (kind: NewTabKind) => void;
  onSplit?: (dir: SplitDir) => void;
}) {
  const [position, setPosition] = useState<{ left: number; top?: number; bottom?: number } | null>(null);
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const id = useId();
  const items = [
    { label: "New agent", Icon: MessageSquare, action: () => onNew("chat") },
    { label: "Terminal", Icon: SquareTerminal, action: () => onNew("terminal") },
    { label: "Files", Icon: FolderTree, action: () => onNew("files") },
    { label: "Browser", Icon: Globe, action: () => onNew("browser") },
    { label: "Blog", Icon: NotebookPen, action: () => onNew("blog") },
    ...(onSplit ? [
      { label: "Split pane right", Icon: Columns2, action: () => onSplit("right") },
      { label: "Split pane down", Icon: Rows2, action: () => onSplit("down") },
    ] : []),
  ];

  function open() {
    const anchor = trigger.current?.getBoundingClientRect();
    if (!anchor) return;
    const below = window.innerHeight - anchor.bottom;
    setPosition({ left: Math.max(4, Math.min(anchor.left, window.innerWidth - 184)),
      ...(below >= items.length * 34 + 12 || below >= anchor.top
        ? { top: anchor.bottom + 4 } : { bottom: window.innerHeight - anchor.top + 4 }) });
  }

  useLayoutEffect(() => {
    if (position) menu.current?.querySelector("button")?.focus();
  }, [position]);

  useEffect(() => {
    if (!position) return;
    function outside(event: PointerEvent) {
      if (!root.current?.contains(event.target as Node)) setPosition(null);
    }
    function resize() { setPosition(null); trigger.current?.focus(); }
    document.addEventListener("pointerdown", outside);
    window.addEventListener("resize", resize);
    return () => { document.removeEventListener("pointerdown", outside); window.removeEventListener("resize", resize); };
  }, [position]);

  function close() { setPosition(null); trigger.current?.focus(); }

  return (
    <div ref={root} className="flex shrink-0 items-center px-1"
      onBlur={(event) => { if (!event.currentTarget.contains(event.relatedTarget)) setPosition(null); }}>
      <button ref={trigger} type="button" className="shell-button" aria-label="New tab" title="New tab"
        aria-haspopup="menu" aria-expanded={position !== null} aria-controls={position ? id : undefined}
        onClick={() => position ? close() : open()}
        onKeyDown={(event) => { if (event.key === "ArrowDown") { event.preventDefault(); if (!position) open(); } }}>
        <Plus size={16} aria-hidden="true" />
      </button>
      {position && <div ref={menu} role="menu" aria-label="New tab actions" id={id} style={position}
        className="fixed z-50 flex max-h-[45vh] w-44 flex-col overflow-y-auto rounded-lg border border-line bg-card py-1 shadow-xl"
        onKeyDown={(event) => {
          const buttons = Array.from(event.currentTarget.querySelectorAll("button"));
          const index = buttons.findIndex((button) => button === document.activeElement);
          if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); close(); return; }
          if (event.key === "Tab") { trigger.current?.focus(); setPosition(null); return; }
          const next = event.key === "Home" ? 0 : event.key === "End" ? buttons.length - 1
            : event.key === "ArrowDown" ? (index + 1) % buttons.length
            : event.key === "ArrowUp" ? (index - 1 + buttons.length) % buttons.length : -1;
          if (next >= 0) { event.preventDefault(); buttons[next]?.focus(); }
        }}>
        {items.map(({ label, Icon, action }) => (
          <button key={label} type="button" tabIndex={-1} role="menuitem" onClick={() => { close(); action(); }}
            className="flex w-full shrink-0 cursor-pointer items-center gap-2 px-3 py-1.5 text-start text-[13px] text-text hover:bg-hover">
            <Icon size={14} aria-hidden="true" /><span>{label}</span>
          </button>
        ))}
      </div>}
    </div>
  );
}
