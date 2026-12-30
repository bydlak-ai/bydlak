import { Suspense, useCallback, useEffect, useRef, useState } from "react";

import { ProjectView } from "./components/ProjectView";
import { ChatTab, type ChatDraftHandle } from "./components/ChatTab";
import { HistoryView } from "./components/HistoryView";
import { RunView, type RunRef } from "./components/RunView";
import { lazyPanel } from "./lib/lazyPanel";

// Code-split the heavy companion-tab bodies out of the main bundle: xterm
// (TerminalView), the surface viewers (SurfaceView), and the settings panel
// load on first use instead of on every cold start. Chat is the start page,
// so its path stays eager.
const SettingsView = lazyPanel(() =>
  import("./components/SettingsView").then((m) => ({ default: m.SettingsView })),
);
import type { SettingsPage } from "./components/SettingsView";
const SurfaceView = lazyPanel(() =>
  import("./components/SurfaceView").then((m) => ({ default: m.SurfaceView })),
);
const PlanView = lazyPanel(() =>
  import("./components/PlanView").then((m) => ({ default: m.PlanView })),
);
const TerminalView = lazyPanel(() =>
  import("./components/TerminalView").then((m) => ({ default: m.TerminalView })),
);
import { TabStrip, tabId, tabPanelId, type NewTabKind, type TabInfo } from "./components/TabStrip";
import { WorkspaceShell } from "./components/WorkspaceShell";
import {
  closeTerminal,
  createTerminal,
  createBrowserTab,
  fetchLLM,
  listBrowserTabs,
  writeFile,
  type SessionSummary,
} from "./lib/api";
import { defaultBlogTemplate } from "./lib/blog";
import {
  computePlaces,
  panesOf,
  removePane,
  setSplitRatio,
  splitPane,
  type DividerPlace,
  type LayoutNode,
  type SplitDir,
} from "./lib/layout";
import { dirSurface, fileSurface, surfaceTitle, type Surface, type UICommand } from "./lib/surface";
import { sameTerm, termTitle, type TermRef } from "./lib/term";
import { errMsg, toastError } from "./lib/toast";
import { type Workspace, saveWorkspace } from "./lib/workspace";
import { useMediaQuery } from "./lib/useMediaQuery";
import { Toasts } from "./components/Toasts";

export interface TabState extends TabInfo {
  /** Session to resume (from history); null opens fresh. */
  resumeId: string | null;
  /** Bound session id once the seam assigns/confirms one. */
  sessionId: string | null;
  /** User renamed this tab — the first-prompt auto-title won't override it. */
  titlePinned: boolean;
  draftSeed?: string;
  /** The pane (split-tree leaf) this tab lives in. */
  pane: number;
  /** kind "surface": the opened artifact this tab renders instead of a chat. */
  surface?: Surface;
  /** kind "run": the sub-agent run this tab watches instead of a chat. */
  run?: RunRef;
  /** kind "terminal": the job or shell this tab is a window onto. */
  term?: TermRef;
  /** kind "plan": a node in the plan this tab shows the goal tree for. */
  planNode?: number;
  /** kind "settings": the page the panel opens on (undefined → General). */
  settingsPage?: SettingsPage;
}

/**
 * The whole window in one value, so every mutation can uphold the invariants
 * in one place (see normalize): every pane in the tree has at least one tab,
 * and focus points at a pane that exists.
 */
export interface Layout {
  root: LayoutNode;
  tabs: TabState[];
  /** Preferred active tab per pane; falls back to the pane's last tab. */
  paneActive: Record<number, number>;
  /** The pane that owns the keyboard: ambient notices and new tabs land here. */
  focusedPane: number;
  /** Bumped on explicit activation so the focused chat refocuses its composer. */
  focusTick: number;
}

type LiveLayout = Layout & { parked?: TabState[] };

const TAB_TITLE_MAX = 40;
const RATIO_MIN = 0.2;
const RATIO_MAX = 0.8;
/** TabStrip height (h-9) — a pane is its strip plus the chat below it. */
const STRIP_PX = 36;

function tabTitle(text: string): string {
  const line = text.split("\n")[0].trim();
  return line.length > TAB_TITLE_MAX ? line.slice(0, TAB_TITLE_MAX) + "…" : line;
}

function freshTab(key: number, pane: number, resume?: SessionSummary): TabState {
  return {
    key,
    title: resume ? resume.title || resume.id : null,
    draft: !resume,
    busy: false,
    resumeId: resume?.id ?? null,
    sessionId: resume?.id ?? null,
    titlePinned: false,
    pane,
  };
}

function surfaceTab(key: number, pane: number, surface: Surface): TabState {
  return {
    key,
    title: surfaceTitle(surface),
    busy: false,
    kind: "surface",
    surface,
    resumeId: null,
    sessionId: null,
    titlePinned: false,
    pane,
  };
}

function runTab(key: number, pane: number, run: RunRef): TabState {
  return {
    key,
    title: run.label,
    busy: false,
    kind: "run",
    run,
    resumeId: null,
    sessionId: null,
    titlePinned: false,
    pane,
  };
}

function termTab(key: number, pane: number, term: TermRef): TabState {
  return {
    key,
    title: termTitle(term),
    busy: false,
    kind: "terminal",
    term,
    resumeId: null,
    sessionId: null,
    titlePinned: false,
    pane,
  };
}

function projectTab(key: number, pane: number): TabState {
  return {
    key,
    title: "Project",
    busy: false,
    kind: "activity",
    resumeId: null,
    sessionId: null,
    titlePinned: false,
    pane,
  };
}

function planTab(key: number, pane: number, node: number): TabState {
  return {
    key,
    title: `Plan #${node}`,
    busy: false,
    kind: "plan",
    planNode: node,
    resumeId: null,
    sessionId: null,
    titlePinned: false,
    pane,
  };
}

function historyTab(key: number, pane: number): TabState {
  return {
    key,
    title: "History",
    busy: false,
    kind: "history",
    resumeId: null,
    sessionId: null,
    titlePinned: false,
    pane,
  };
}

function settingsTab(key: number, pane: number, page?: SettingsPage): TabState {
  return {
    key,
    title: "Settings",
    busy: false,
    kind: "settings",
    resumeId: null,
    sessionId: null,
    titlePinned: false,
    pane,
    settingsPage: page,
  };
}

/**
 * Re-establish the layout invariants after any mutation: a pane left with no
 * tabs collapses out of the tree (its sibling inherits the space), and focus
 * snaps back to a real pane if its own vanished.
 */
function normalize<T extends Layout>(s: T): T {
  let root = s.root;
  for (const pane of panesOf(root)) {
    if (!s.tabs.some((t) => t.pane === pane)) {
      root = removePane(root, pane) ?? root;
    }
  }
  const panes = panesOf(root);
  const focusedPane = panes.includes(s.focusedPane) ? s.focusedPane : panes[0];
  if (root === s.root && focusedPane === s.focusedPane) return s;
  return { ...s, root, focusedPane };
}

/** The pane's visible tab: the preferred one if it's still here, else the last. */
function activeKeyIn(tabs: TabState[], pane: number, preferred: number | undefined): number {
  const own = tabs.filter((t) => t.pane === pane);
  if (preferred !== undefined && own.some((t) => t.key === preferred)) return preferred;
  return own.length > 0 ? own[own.length - 1].key : -1;
}

const pct = (f: number) => `${f * 100}%`;

/**
 * The agent panel: Cursor-style tab strips over independent chat tabs, in an
 * editor-style split tree — each split divides the FOCUSED pane right or
 * down, recursively, with a draggable divider per split. Every tab is its own
 * seam connection, so agents run concurrently; switching tabs and resizing
 * panes is pure UI. History opens past sessions into new tabs.
 *
 * Strips, chats, and dividers are all flat keyed children of one relative
 * container, absolutely positioned from the tree's rectangles. A chat never
 * changes parents when the tree restructures, so its connection survives
 * splits, merges, and cross-pane tab drags.
 */
export default function App({ workspace }: { workspace: Workspace }) {
  const { restored } = workspace;
  const nextKey = useRef(restored?.nextKey ?? 2); // tab keys (tab 1 exists)
  const nextId = useRef(restored?.nextId ?? 2); // pane / split ids (pane 1 exists)
  const [layout, setLayout] = useState<LiveLayout>(() =>
    // normalize repairs any drift in the restored blob (an orphaned pane, a
    // focus on a pane that's gone) before it ever reaches the renderer.
    restored
      ? normalize(restored.layout)
      : {
          root: { kind: "pane", id: 1 },
          tabs: [freshTab(1, 1)],
          paneActive: { 1: 1 },
          focusedPane: 1,
          focusTick: 0,
        },
  );

  // Mirror the window to storage so the next reload restores it. Debounced:
  // a divider drag fires setRatio per pointer-move and activation bumps
  // focusTick — without this, every frame would re-serialize the whole tree.
  const initialLayout = useRef(layout);
  const saving = useRef(Promise.resolve());
  useEffect(() => {
    if (layout === initialLayout.current) return;
    let queued = false;
    const flush = () => {
      if (queued) return;
      queued = true;
      const { parked: _parked, ...snapshot } = layout;
      const tabs = snapshot.tabs.map(({ draftSeed: _draftSeed, ...tab }) => tab);
      saving.current = saving.current.then(() => saveWorkspace(workspace.key, { ...snapshot, tabs }))
        .catch((e: unknown) => toastError(errMsg(e)));
    };
    const t = setTimeout(flush, 250);
    window.addEventListener("pagehide", flush);
    return () => {
      clearTimeout(t);
      window.removeEventListener("pagehide", flush);
    };
  }, [layout, workspace.key]);
  const rootRef = useRef<HTMLDivElement>(null);
  const chatDrafts = useRef(new Map<number, ChatDraftHandle>());
  const [lastChatKey, setLastChatKey] = useState<number>();
  const restoreTabFocus = useRef(false);
  // Key of the tab being dragged; the strip paints a drop line at the hovered
  // insertion point and the actual move (across panes too) commits on drop.
  const dragTab = useRef<number | null>(null);

  const patchTab = useCallback((key: number, patch: Partial<TabState>) => {
    setLayout((s) => ({
      ...s,
      tabs: s.tabs.map((t) => (t.key === key ? { ...t, ...patch } : t)),
      parked: patch.busy === false ? s.parked?.filter((t) => t.key !== key)
        : s.parked?.map((t) => t.key === key ? { ...t, ...patch } : t),
    }));
  }, []);

  const newTab = useCallback((resume?: SessionSummary, pane?: number, draftSeed?: string) => {
    setLayout((s) => {
      const into = pane ?? s.focusedPane;
      const tab = { ...freshTab(nextKey.current++, into, resume), draftSeed };
      return normalize({
        ...s,
        tabs: [...s.tabs, tab],
        paneActive: { ...s.paneActive, [into]: tab.key },
        focusedPane: into,
        focusTick: s.focusTick + 1,
      });
    });
  }, []);

  const closeTab = useCallback((key: number, keyboard = false) => {
    if (keyboard) restoreTabFocus.current = true;
    setLayout((s) => {
      // Closing a shell tab hangs up its PTY — the tab IS the shell's
      // lifetime. Job terminals are only windows; the job runs on.
      const closing = s.tabs.find((t) => t.key === key);
      if (closing?.kind === "terminal" && closing.term?.kind === "shell") {
        void closeTerminal(closing.term.id);
      }
      if (!closing) return s;
      const rest = s.tabs.filter((t) => t.key !== key);
      // A closed chat still owns its stream until the in-flight turn settles.
      const parked = closing.busy && (!closing.kind || closing.kind === "chat")
        ? [...(s.parked ?? []), closing] : s.parked;
      if (rest.length === 0) {
        // The last chat anywhere: the window resets to one pane, one fresh tab.
        const pane = nextId.current++;
        const tab = freshTab(nextKey.current++, pane);
        return {
          root: { kind: "pane", id: pane },
          tabs: [tab],
          paneActive: { [pane]: tab.key },
          focusedPane: pane,
          focusTick: s.focusTick + 1,
          parked,
        };
      }
      const paneActive = { ...s.paneActive };
      if (activeKeyIn(s.tabs, closing.pane, paneActive[closing.pane]) === key) {
        const neighbors = s.tabs.filter((tab) => tab.pane === closing.pane);
        const index = neighbors.indexOf(closing);
        paneActive[closing.pane] = (neighbors[index + 1] ?? neighbors[index - 1])?.key ?? -1;
      }
      return normalize({ ...s, tabs: rest, paneActive, parked, focusTick: s.focusTick + 1 });
    });
  }, []);

  const activateTab = useCallback(
    (key: number, keyboard = false) => {
      if (keyboard) restoreTabFocus.current = true;
      setLayout((s) => {
        const tab = s.tabs.find((t) => t.key === key);
        if (!tab) return s;
        const paneActive = { ...s.paneActive, [tab.pane]: key };
        return {
          ...s,
          paneActive,
          focusedPane: tab.pane,
          focusTick: s.focusTick + 1,
        };
      });
    },
    [],
  );

  const renameTab = useCallback(
    (key: number, title: string) => {
      patchTab(key, { title, titlePinned: true });
    },
    [patchTab],
  );

  /** Drag-reorder: move fromKey before/after toKey, adopting its pane. The
   *  chats are keyed children of one container, so the move never unmounts a
   *  connection. */
  const moveTab = useCallback((fromKey: number, toKey: number, before: boolean) => {
    setLayout((s) => {
      const fromIdx = s.tabs.findIndex((t) => t.key === fromKey);
      if (fromIdx === -1) return s;
      const moved = s.tabs[fromIdx];
      const rest = s.tabs.filter((t) => t.key !== fromKey);
      const toIdx = rest.findIndex((t) => t.key === toKey);
      if (toIdx === -1) return s;
      const target = rest[toIdx];
      const insertAt = before ? toIdx : toIdx + 1;
      if (insertAt === fromIdx && moved.pane === target.pane) return s;
      rest.splice(
        insertAt,
        0,
        moved.pane === target.pane ? moved : { ...moved, pane: target.pane },
      );
      return normalize({
        ...s,
        tabs: rest,
        paneActive: { ...s.paneActive, [target.pane]: fromKey },
      });
    });
  }, []);

  /** A tab dropped on a strip's empty background lands at that pane's end. */
  const moveTabToPane = useCallback((key: number, pane: number) => {
    setLayout((s) => {
      const tab = s.tabs.find((t) => t.key === key);
      if (!tab) return s;
      const rest = s.tabs.filter((t) => t.key !== key);
      rest.push(tab.pane === pane ? tab : { ...tab, pane });
      return normalize({
        ...s,
        tabs: rest,
        paneActive: { ...s.paneActive, [pane]: key },
        focusedPane: pane,
        focusTick: s.focusTick + 1,
      });
    });
  }, []);

  /**
   * Editor-style split: the FOCUSED pane divides in two, the new pane opens a
   * fresh chat and takes focus. Splits nest — splitting an already-split
   * pane's half divides just that half. Panes close by closing their last
   * tab (normalize collapses the empty pane back into its sibling).
   */
  const splitFocused = useCallback((dir: SplitDir) => {
    setLayout((s) => {
      const splitId = nextId.current++;
      const paneId = nextId.current++;
      const tab = freshTab(nextKey.current++, paneId);
      return normalize({
        ...s,
        root: splitPane(s.root, s.focusedPane, dir, splitId, paneId),
        tabs: [...s.tabs, tab],
        paneActive: { ...s.paneActive, [paneId]: tab.key },
        focusedPane: paneId,
        focusTick: s.focusTick + 1,
      });
    });
  }, []);

  const setRatio = useCallback((split: number, ratio: number) => {
    setLayout((s) => ({ ...s, root: setSplitRatio(s.root, split, ratio) }));
  }, []);

  /**
   * Open (or refresh) a companion tab beside the chat that produced it —
   * the one mechanic every non-chat tab kind shares: re-use a matching open
   * tab (reference refreshed, raised to front); else the next pane over;
   * else a fresh split to the chat's right.
   *
   * The companion's pane becomes the focused one, so layout actions (a split,
   * a + new tab) land on the panel the user just got, not the chat it sprang
   * from — without it, splitting "the browser" silently split the chat
   * instead. The composer keyboard still stays with the chat: focusTick is
   * NOT bumped, so the chat's textarea keeps the DOM focus it already holds
   * (a shell the user asks for takes the keyboard separately, in newShellTab).
   */
  const openAside = useCallback(
    (
      fromKey: number,
      matches: (t: TabState) => boolean,
      refresh: (t: TabState) => TabState,
      make: (key: number, pane: number) => TabState,
    ) => {
      setLayout((s) => {
        const from = s.tabs.find((t) => t.key === fromKey);
        if (!from) return s;
        const existing = s.tabs.find(matches);
        if (existing) {
          return {
            ...s,
            tabs: s.tabs.map((t) => (t.key === existing.key ? refresh(t) : t)),
            paneActive: { ...s.paneActive, [existing.pane]: existing.key },
            focusedPane: existing.pane,
          };
        }
        const panes = panesOf(s.root);
        const beside = panes[panes.indexOf(from.pane) + 1];
        if (beside !== undefined) {
          const tab = make(nextKey.current++, beside);
          return {
            ...s,
            tabs: [...s.tabs, tab],
            paneActive: { ...s.paneActive, [beside]: tab.key },
            focusedPane: beside,
          };
        }
        const splitId = nextId.current++;
        const paneId = nextId.current++;
        const tab = make(nextKey.current++, paneId);
        return {
          ...s,
          root: splitPane(s.root, from.pane, "right", splitId, paneId),
          tabs: [...s.tabs, tab],
          paneActive: { ...s.paneActive, [paneId]: tab.key },
          focusedPane: paneId,
        };
      });
    },
    [],
  );

  /** Show a surface (a shown file) beside the chat that produced it. */
  const openSurface = useCallback(
    (fromKey: number, surface: Surface) =>
      openAside(
        fromKey,
        (t) => t.kind === "surface" && t.surface?.path === surface.path,
        (t) => ({ ...t, surface, title: t.titlePinned ? t.title : surfaceTitle(surface) }),
        (key, pane) => surfaceTab(key, pane, surface),
      ),
    [openAside],
  );

  /**
   * Show a sub-agent run beside the chat that spawned it. The run tab polls
   * on its own, so it stays live however long the run takes — and survives
   * the parent chat's tab closing.
   */
  const openRun = useCallback(
    (fromKey: number, run: RunRef) =>
      openAside(
        fromKey,
        (t) => t.kind === "run" && t.run?.session === run.session,
        (t) => ({ ...t, run, title: t.titlePinned ? t.title : run.label }),
        (key, pane) => runTab(key, pane, run),
      ),
    [openAside],
  );

  /**
   * Open a discussion branch's child session as a live chat tab beside its
   * parent, so the two threads run side by side. It is a full chat tab (its own
   * seam, composer, and transcript) seeded by the child session id — unlike a
   * run tab, the branch is interactive: the user discusses in it and then
   * accepts from the parent. The title is the highlighted quote.
   */
  const openBranchTab = useCallback(
    (fromKey: number, child: string, label: string) => {
      const title = label
        ? `⤷ ${label.length > 24 ? label.slice(0, 24) + "…" : label}`
        : "⤷ discussion";
      openAside(
        fromKey,
        (t) =>
          (!t.kind || t.kind === "chat") &&
          (t.sessionId === child || t.resumeId === child),
        (t) => t,
        (key, pane) => ({
          ...freshTab(key, pane),
          title,
          draft: false,
          resumeId: child,
          sessionId: child,
        }),
      );
    },
    [openAside],
  );

  /**
   * Show a terminal beside the chat: an agent command's live journal (a job
   * terminal, from its card or the background bar) or an interactive shell.
   * A job already open re-uses its tab — the same job seen from two cards is
   * one terminal.
   */
  const openTerminal = useCallback(
    (fromKey: number, term: TermRef) =>
      openAside(
        fromKey,
        (t) => t.kind === "terminal" && !!t.term && sameTerm(t.term, term),
        (t) => ({ ...t, term, title: t.titlePinned ? t.title : termTitle(term) }),
        (key, pane) => termTab(key, pane, term),
      ),
    [openAside],
  );

  /**
   * A fresh interactive shell, user-initiated: spawned on the host, opened
   * as a tab in the focused pane, and given the keyboard — unlike the
   * companion tabs, a shell the user asked for is something to type into.
   */
  const newShellTab = useCallback(() => {
    createTerminal()
      .then((info) => {
        setLayout((s) => {
          const into = s.focusedPane;
          const tab = termTab(nextKey.current++, into, {
            kind: "shell",
            id: info.id,
            cwd: info.cwd,
          });
          return normalize({
            ...s,
            tabs: [...s.tabs, tab],
            paneActive: { ...s.paneActive, [into]: tab.key },
            focusedPane: into,
            focusTick: s.focusTick + 1,
          });
        });
      })
      .catch((e: unknown) => toastError(`New terminal failed: ${errMsg(e)}`));
  }, []);

  /**
   * Open (or focus) a singleton tab in the focused pane: a place you return
   * to, not one you accumulate. An already-open match is raised and given
   * focus; otherwise a fresh one opens in the focused pane and takes the
   * keyboard. This is the user-initiated counterpart to openAside, and the
   * shared mechanic behind the files browser, activity, and history tabs.
   */
  const openSingleton = useCallback(
    (matches: (t: TabState) => boolean, make: (key: number, pane: number) => TabState) => {
      setLayout((s) => {
        const existing = s.tabs.find(matches);
        if (existing) {
          return {
            ...s,
            paneActive: { ...s.paneActive, [existing.pane]: existing.key },
            focusedPane: existing.pane,
            focusTick: s.focusTick + 1,
          };
        }
        const into = s.focusedPane;
        const tab = make(nextKey.current++, into);
        return normalize({
          ...s,
          tabs: [...s.tabs, tab],
          paneActive: { ...s.paneActive, [into]: tab.key },
          focusTick: s.focusTick + 1,
        });
      });
    },
    [],
  );

  /**
   * The file browser, user-initiated: one tab browsing the workspace root.
   * An already-open browser is focused, wherever its navigation has taken
   * it — "the files" is a place you return to, not a tab you accumulate.
   * (More browsers can still exist: the agent's show on a directory opens
   * its own, deduped by path like any surface.)
   */
  const openFilesTab = useCallback(
    () =>
      openSingleton(
        (t) => t.kind === "surface" && t.surface?.kind === "dir",
        (key, pane) => surfaceTab(key, pane, dirSurface(".")),
      ),
    [openSingleton],
  );

  /** An index search hit: the file in a tab of its own (the viewer has no
   *  line anchors, so it opens at the top). */
  const openFileTab = useCallback(
    (path: string) =>
      openSingleton(
        (t) => t.kind === "surface" && t.surface?.kind !== "dir" && t.surface?.path === path,
        (key, pane) => surfaceTab(key, pane, fileSurface(path)),
      ),
    [openSingleton],
  );

  /**
   * The live browser, user-initiated: focus the active tab's panel, creating
   * a fresh browser tab when none are open. Each browser tab has its own
   * stream and its own panel (deduped per stream), so this and the agent's
   * auto-opened panels are windows onto the same shared Chrome's tab table.
   */
  const openBrowserTab = useCallback(() => {
    listBrowserTabs()
      .then(async (tabs) => {
        const target =
          tabs.find((t) => t.active) ?? tabs[0] ?? (await createBrowserTab());
        openSingleton(
          (t) => t.kind === "surface" && t.surface?.path === target.stream,
          (key, pane) =>
            surfaceTab(key, pane, {
              kind: "screencast",
              path: target.stream,
              title: `Browser ${target.id}`,
            }),
        );
      })
      .catch((e: unknown) =>
        // A dead endpoint or downed Chrome must not be a silent no-op.
        toastError(`Browser failed to open: ${errMsg(e)}`),
      );
  }, [openSingleton]);

  const openDirectoryRun = useCallback((session: SessionSummary) => {
    openSingleton(
      (t) => t.kind === "run" && t.run?.session === session.id,
      (key, pane) => runTab(key, pane, { session: session.id, label: session.title }),
    );
  }, [openSingleton]);

  const openProjectTab = useCallback(
    () => openSingleton((t) => t.kind === "activity", projectTab),
    [openSingleton],
  );

  /** The landing screen behind the header logo: the first chat tab nobody has
   *  prompted yet, or a new one if every chat is in use. */
  const openHome = useCallback(
    () => openSingleton(
      (t) => (t.kind === undefined || t.kind === "chat") && t.draft === true,
      (key, pane) => freshTab(key, pane),
    ),
    [openSingleton],
  );

  /** Session history as a singleton tab — the searchable list of past
   *  agents, picking one opens (or focuses) its chat. */
  const openHistoryTab = useCallback(
    () => openSingleton((t) => t.kind === "history", historyTab),
    [openSingleton],
  );

  /** The plan detail view for a node, as a tab — clicking a standing
   *  obligation opens (or focuses) its plan's goal tree and code. Deduped by
   *  node so re-clicking the same task raises its tab instead of stacking. */
  const openPlanTab = useCallback(
    (node: number) =>
      openSingleton(
        (t) => t.kind === "plan" && t.planNode === node,
        (key, pane) => planTab(key, pane, node),
      ),
    [openSingleton],
  );

  /** A fresh blank blog: seed a new blog/<date>.html from the default template,
   *  write it to disk, then open it in its own tab — which routes to the
   *  WYSIWYG BlogSurface editor (isBlogPath). Unlike /blog (a research run),
   *  this is an empty article ready to type into. */
  const newBlogTab = useCallback((pane?: number) => {
    const date = new Date().toISOString().slice(0, 10);
    const stamp = Date.now().toString(36);
    const path = `blog/untitled-${date}-${stamp}.html`;
    writeFile(path, defaultBlogTemplate())
      .then(() => {
        setLayout((s) => {
          const into = pane ?? s.focusedPane;
          const surface: Surface = { kind: "canvas", path, title: "Untitled blog" };
          const tab = surfaceTab(nextKey.current++, into, surface);
          return normalize({
            ...s,
            tabs: [...s.tabs, tab],
            paneActive: { ...s.paneActive, [into]: tab.key },
            focusedPane: into,
            focusTick: s.focusTick + 1,
          });
        });
      })
      .catch((e) => toastError(errMsg(e)));
  }, []);

  /** The settings panel as a singleton tab, opened from the top-left gear. */
  const openSettingsTab = useCallback(
    () => openSingleton((t) => t.kind === "settings", settingsTab),
    [openSingleton],
  );

  /** Onboarding: the same singleton settings tab, but landed on the Provider
   *  page — where a first run with no configured provider needs to go. */
  const openProviderSetup = useCallback(
    () =>
      openSingleton(
        (t) => t.kind === "settings",
        (key, pane) => settingsTab(key, pane, "provider"),
      ),
    [openSingleton],
  );

  // First run with no provider configured can't talk to a model at all, so
  // there's nothing to do in a chat yet — take the user straight to the
  // Provider settings instead of a dead composer. A missing /api/llm (no
  // config dir, so nothing to configure here) is left alone.
  useEffect(() => {
    if (restored) return;
    fetchLLM()
      .then((info) => {
        if (!info.key_set) openProviderSetup();
      })
      .catch(() => {});
  }, [openProviderSetup, restored]);

  /** A job terminal's "shell here": continue the job's work by hand, in its
   * directory, in a live shell beside it. */
  const openShellBeside = useCallback(
    (fromKey: number, cwd?: string) => {
      createTerminal(cwd)
        .then((info) =>
          openTerminal(fromKey, { kind: "shell", id: info.id, cwd: info.cwd }),
        )
        .catch((e: unknown) => toastError(`New terminal failed: ${errMsg(e)}`));
    },
    [openTerminal],
  );

  /**
   * Execute a UI command from the agent's `ui` tool. Open spawns a panel:
   * a terminal (fresh shell beside the chat that asked — the companion
   * mechanic, the chat keeps the keyboard) or one of the singleton views.
   * Close targets companion tabs only (never a chat — closing the
   * conversation out from under the user would be hostile); focus may raise
   * any tab. "all" closes every companion panel. Matching is a
   * case-insensitive substring of a tab's title or its surface path, so the
   * agent can name a panel the way it sees it ("Browser", a filename).
   */
  const controlUI = useCallback(
    (fromKey: number, cmd: UICommand) => {
      if (cmd.action === "open") {
        switch (cmd.panel) {
          case "chat":
            newTab();
            return;
          case "terminal":
            openShellBeside(fromKey, cmd.cwd);
            return;
          case "browser":
            openBrowserTab();
            return;
          case "files":
            openFilesTab();
            return;
          case "activity":
            openProjectTab();
            return;
          case "history":
            openHistoryTab();
            return;
          case "settings":
            openSettingsTab();
            return;
          default: {
            const exhaustive: never = cmd.panel;
            return exhaustive;
          }
        }
      }
      const q = cmd.target.toLowerCase();
      const hit = (t: TabState) =>
        (t.title ?? "").toLowerCase().includes(q) ||
        (t.surface?.path ?? "").toLowerCase().includes(q);
      if (cmd.action === "close") {
        // Companion tabs only — never a conversation. A chat tab's kind is
        // UNDEFINED (freshTab sets no kind; "chat" is the default), so the
        // guard must treat missing-kind as chat too.
        const targets = layout.tabs.filter(
          (t) => t.kind !== undefined && t.kind !== "chat" && (cmd.target === "all" || hit(t)),
        );
        targets.forEach((t) => closeTab(t.key));
        return;
      }
      const focusTarget =
        cmd.target === "all" ? undefined : layout.tabs.find(hit);
      if (focusTarget) activateTab(focusTarget.key);
    },
    [
      layout.tabs,
      closeTab,
      activateTab,
      newTab,
      openShellBeside,
      openBrowserTab,
      openFilesTab,
      openProjectTab,
      openHistoryTab,
      openSettingsTab,
    ],
  );

  const focusPane = useCallback((pane: number) => {
    setLayout((s) => (s.focusedPane === pane ? s : { ...s, focusedPane: pane }));
  }, []);

  /**
   * The strip's + menu picked a tab type. Non-chat kinds open in the focused
   * pane, so focus the strip's pane first — the queued updates apply in order.
   */
  const newTabOfKind = useCallback(
    (kind: NewTabKind, pane: number) => {
      switch (kind) {
        case "chat":
          newTab(undefined, pane);
          break;
        case "terminal":
          focusPane(pane);
          newShellTab();
          break;
        case "files":
          focusPane(pane);
          openFilesTab();
          break;
        case "browser":
          focusPane(pane);
          openBrowserTab();
          break;
        case "blog":
          newBlogTab(pane);
          break;
        default: {
          const exhaustive: never = kind;
          throw new Error(`unknown tab kind: ${String(exhaustive)}`);
        }
      }
    },
    [
      newTab,
      focusPane,
      newShellTab,
      openFilesTab,
      openBrowserTab,
      newBlogTab,
    ],
  );

  const openSession = useCallback((summary: SessionSummary) => {
    setLayout((s) => {
      const matches = (t: TabState) => t.sessionId === summary.id || t.resumeId === summary.id;
      const existing = s.tabs.find(matches);
      const parked = existing ? undefined : s.parked?.find(matches);
      const into = existing?.pane ?? s.focusedPane;
      const tab = existing ?? (parked ? { ...parked, pane: into } : freshTab(nextKey.current++, into, summary));
      return {
        ...s,
        tabs: existing ? s.tabs : [...s.tabs, tab],
        parked: parked ? s.parked?.filter((t) => t.key !== parked.key) : s.parked,
        paneActive: { ...s.paneActive, [into]: tab.key },
        focusedPane: into,
        focusTick: s.focusTick + 1,
      };
    });
  }, []);

  const dragHandlers = (pane: number) => ({
    onStart: (key: number) => {
      dragTab.current = key;
    },
    onDropTab: (key: number, before: boolean) => {
      const from = dragTab.current;
      if (from !== null && from !== key) moveTab(from, key, before);
      dragTab.current = null;
    },
    onEnd: () => {
      dragTab.current = null;
    },
    onDropStrip: () => {
      const from = dragTab.current;
      if (from !== null) moveTabToPane(from, pane);
      dragTab.current = null;
    },
  });

  const { tabs, root, paneActive, focusedPane, focusTick } = layout;

  // Phones have no room for side-by-side panes: below `sm` we render only the
  // focused pane, full-bleed, so a split made on desktop never strands the
  // user in a half-width column on mobile. The split tree is untouched —
  // widen the window and the other panes reappear exactly where they were.
  const narrow = useMediaQuery("(max-width: 639px)");
  const allPlaces = computePlaces(root);
  const places =
    narrow && allPlaces.panes.length > 1
      ? {
          panes: [
            {
              pane: focusedPane,
              rect: { x: 0, y: 0, w: 1, h: 1 },
            },
          ],
          dividers: [],
        }
      : allPlaces;
  const paneRect = new Map(places.panes.map((p) => [p.pane, p.rect]));
  const activeKey = new Map(
    places.panes.map((p) => [p.pane, activeKeyIn(tabs, p.pane, paneActive[p.pane])]),
  );
  const titlePane = narrow ? null : allPlaces.panes[0].pane;
  const selectedKey = activeKey.get(focusedPane) ?? -1;
  const selected = tabs.find((t) => t.key === selectedKey);
  const selectedChatKey = selected && (!selected.kind || selected.kind === "chat") ? selected.key : undefined;
  useEffect(() => {
    if (selectedChatKey !== undefined) setLastChatKey(selectedChatKey);
  }, [selectedChatKey]);
  const chats = tabs.filter((tab) => !tab.kind || tab.kind === "chat");
  const mentionTarget = chats.find((tab) => tab.key === lastChatKey)
    ?? chats.find((tab) => activeKey.get(tab.pane) === tab.key)
    ?? chats.at(-1);
  const allTabs = [...tabs, ...(layout.parked ?? [])];
  const chatSession = (tab: TabState) => !tab.kind || tab.kind === "chat" ? tab.sessionId : null;
  const busySessions = new Set(allTabs.flatMap((tab) => tab.busy ? (chatSession(tab) ?? []) : []));
  const directoryId = (tab: TabState) => tab.kind === "run" ? tab.run?.session : chatSession(tab);
  const openSessions = new Set(tabs.flatMap((tab) => directoryId(tab) ?? []));
  const panes = allPlaces.panes.map(({ pane }) => ({
    id: pane,
    title: tabs.find((tab) => tab.key === activeKeyIn(tabs, pane, paneActive[pane]))?.title || "New session",
  }));
  const activeTool = selected?.kind === "activity" ? "project"
    : selected?.kind === "surface" ? selected.surface?.kind === "dir" ? "files" : selected.surface?.kind === "screencast" ? "browser" : undefined
    : selected?.kind === "history" || selected?.kind === "run" || selected?.kind === "terminal" || selected?.kind === "settings" ? selected.kind : undefined;

  useEffect(() => {
    if (!restoreTabFocus.current) return;
    restoreTabFocus.current = false;
    document.getElementById(tabId(selectedKey))?.focus();
  }, [focusTick, selectedKey]);

  const strip = (pane: number) => (
    <TabStrip
      key={`strip-${pane}`}
      tabs={tabs.filter((t) => t.pane === pane)}
      label={`Pane ${panes.findIndex(({ id }) => id === pane) + 1} tabs`}
      activeKey={activeKey.get(pane) ?? -1}
      canClose={tabs.length > 1 || tabs[0]?.draft === false || Boolean(tabs[0]?.kind || tabs[0]?.title)}
      onActivate={activateTab}
      onClose={(key, keyboard) => {
        focusPane(pane);
        closeTab(key, keyboard);
      }}
      onRename={renameTab}
      onNew={(kind) => newTabOfKind(kind, pane)}
      onSplit={narrow ? undefined : (dir) => { focusPane(pane); splitFocused(dir); }}
      onMove={moveTab}
      drag={dragHandlers(pane)}
    />
  );

  return (
    <WorkspaceShell
      titleTabs={titlePane === null ? null : strip(titlePane)}
      actions={{ newSession: newTab, home: openHome, session: openSession, run: openDirectoryRun, project: openProjectTab, files: openFilesTab,
        terminal: newShellTab, browser: openBrowserTab, history: openHistoryTab,
        settings: openSettingsTab, file: openFileTab, split: splitFocused, pane: focusPane }}
      activeSession={selected ? directoryId(selected) ?? null : null}
      activeTool={activeTool}
      openSessions={openSessions}
      busySessions={busySessions}
      panes={panes}
      focusedPane={focusedPane}
      narrow={narrow}
    >
    <div ref={rootRef} className="relative h-full overflow-hidden">
      {places.panes.filter(({ pane }) => pane !== titlePane).map(({ pane, rect }) => (
        <div key={`strip-${pane}`} className="absolute"
          style={{ left: pct(rect.x), top: pct(rect.y), width: pct(rect.w), height: STRIP_PX }}>
          {strip(pane)}
        </div>
      ))}

      {places.dividers.map((d) => (
        <Divider key={d.split} place={d} containerRef={rootRef} onRatio={setRatio} />
      ))}

      {allTabs.map((tab) => {
        const rect = paneRect.get(tab.pane);
        const visible = rect !== undefined && tab.key === activeKey.get(tab.pane);
        const stripHeight = tab.pane === titlePane ? 0 : STRIP_PX;
        return (
          <div
            key={tab.key}
            id={tabPanelId(tab.key)}
            role="tabpanel"
            aria-labelledby={tabId(tab.key)}
            tabIndex={visible ? 0 : undefined}
            hidden={!visible}
            className={visible ? "absolute flex flex-col" : "hidden"}
            style={
              visible
                ? {
                    left: pct(rect.x),
                    top: `calc(${pct(rect.y)} + ${stripHeight}px)`,
                    width: pct(rect.w),
                    height: `max(0px, calc(${pct(rect.h)} - ${stripHeight}px))`,
                  }
                : undefined
            }
            onPointerDownCapture={() => focusPane(tab.pane)}
            onFocusCapture={() => focusPane(tab.pane)}
          >
            <Suspense
              fallback={<div className="px-4 py-4 text-faint">Loading…</div>}
            >
            {tab.kind === "surface" && tab.surface ? (
              <SurfaceView
                surface={tab.surface}
                active={visible}
                onNavigate={(s) =>
                  patchTab(tab.key, {
                    surface: s,
                    ...(tab.titlePinned ? {} : { title: surfaceTitle(s) }),
                  })
                }
                onOpenFile={(s) => openSurface(tab.key, s)}
                onCloseSelf={() => closeTab(tab.key)}
              />
            ) : tab.kind === "terminal" && tab.term ? (
              <TerminalView
                term={tab.term}
                active={visible}
                onBusy={(busy) => patchTab(tab.key, { busy })}
                onOpenShell={(cwd) => openShellBeside(tab.key, cwd)}
              />
            ) : tab.kind === "run" && tab.run ? (
              <RunView
                run={tab.run}
                active={visible}
                onOpenWorkspaceTerminal={() => openShellBeside(tab.key)}
                onOpenWorkspaceBrowser={openBrowserTab}
                onOpenTerminal={(term) => openTerminal(tab.key, term)}
                onOpenSurface={(surface) => openSurface(tab.key, surface)}
                onBusy={(busy) => patchTab(tab.key, { busy })}
              />
            ) : tab.kind === "activity" ? (
              <ProjectView
                active={visible}
                onUseSkill={(name) => newTab(undefined, tab.pane, `/${name} `)}
                mentionSkill={mentionTarget && {
                  title: mentionTarget.title || "New session",
                  insert: (name) => {
                    const draft = chatDrafts.current.get(mentionTarget.key);
                    if (!draft) return;
                    draft.insertSkill(`/${name}`);
                    activateTab(mentionTarget.key);
                  },
                }}
                onOpenChat={(chat) =>
                  openSession({ id: chat, title: "", updated_at: 0 })
                }
                onOpenPlan={openPlanTab}
                onBusy={(busy) => patchTab(tab.key, { busy })}
              />
            ) : tab.kind === "plan" && tab.planNode !== undefined ? (
              <PlanView node={tab.planNode} active={visible} />
            ) : tab.kind === "history" ? (
              <HistoryView active={visible} busySessions={busySessions} onOpenSession={openSession} />
            ) : tab.kind === "settings" ? (
              <SettingsView initialPage={tab.settingsPage} />
            ) : (
              <ChatTab
                draftSeed={tab.draftSeed}
                draftRef={(draft) => {
                  if (draft) chatDrafts.current.set(tab.key, draft);
                  else chatDrafts.current.delete(tab.key);
                }}
                active={visible}
                focused={visible && tab.pane === focusedPane}
                focusTick={focusTick}
                resumeId={tab.resumeId}
                handle={{
                  onBusy: (busy) => patchTab(tab.key, { busy }),
                  onTitle: (t) =>
                    setLayout((s) => ({
                      ...s,
                      tabs: s.tabs.map((x) =>
                        x.key === tab.key
                          ? { ...x, draft: false, ...(x.titlePinned ? {} : { title: tabTitle(t) }) }
                          : x,
                      ),
                    })),
                  onSession: (id) => patchTab(tab.key, { sessionId: id }),
                  onOpenSurface: (surface) => openSurface(tab.key, surface),
                  onControlUI: (cmd) => controlUI(tab.key, cmd),
                  onOpenRun: (run) => openRun(tab.key, run),
                  onOpenTerminal: (term) => openTerminal(tab.key, term),
                  onOpenPlan: (node) => openPlanTab(node),
                  onConfigureProvider: openProviderSetup,
                  onOpenBranch: (child, label) =>
                    openBranchTab(tab.key, child, label),
                }}
              />
            )}
            </Suspense>
          </div>
        );
      })}
    </div>
    <Toasts />
    </WorkspaceShell>
  );
}

/**
 * One split's seam: a 3px line over the boundary with a slightly wider grab
 * area. Dragging re-balances that split alone — the ratio is measured inside
 * the split's own rectangle, so nested splits resize independently.
 */
function Divider({
  place,
  containerRef,
  onRatio,
}: {
  place: DividerPlace;
  containerRef: React.RefObject<HTMLDivElement | null>;
  onRatio: (split: number, ratio: number) => void;
}) {
  const dragging = useRef(false);
  const vertical = place.dir === "right";
  const ratio = vertical ? (place.at - place.rect.x) / place.rect.w : (place.at - place.rect.y) / place.rect.h;
  const resize = (next: number) => onRatio(place.split, Math.min(RATIO_MAX, Math.max(RATIO_MIN, next)));
  const line: React.CSSProperties = vertical
    ? {
        left: `calc(${pct(place.at)} - 1.5px)`,
        top: pct(place.rect.y),
        width: 3,
        height: pct(place.rect.h),
      }
    : {
        top: `calc(${pct(place.at)} - 1.5px)`,
        left: pct(place.rect.x),
        height: 3,
        width: pct(place.rect.w),
      };
  return (
    <div className="absolute z-10 bg-line" style={line}>
      <div
        role="separator"
        tabIndex={0}
        aria-label={vertical ? "Resize side-by-side panes" : "Resize stacked panes"}
        aria-orientation={vertical ? "vertical" : "horizontal"}
        aria-valuemin={RATIO_MIN * 100}
        aria-valuemax={RATIO_MAX * 100}
        aria-valuenow={Math.round(ratio * 100)}
        onKeyDown={(event) => {
          const decrease = vertical ? "ArrowLeft" : "ArrowUp";
          const increase = vertical ? "ArrowRight" : "ArrowDown";
          const next = event.key === decrease ? ratio - .05 : event.key === increase ? ratio + .05
            : event.key === "Home" ? RATIO_MIN : event.key === "End" ? RATIO_MAX : null;
          if (next === null) return;
          event.preventDefault();
          resize(next);
        }}
        className={`absolute touch-none transition-colors hover:bg-accent/50 active:bg-accent/70 ${
          vertical
            ? "-inset-x-1 inset-y-0 cursor-col-resize"
            : "inset-x-0 -inset-y-1 cursor-row-resize"
        }`}
        onPointerDown={(e) => {
          e.preventDefault();
          dragging.current = true;
          e.currentTarget.setPointerCapture(e.pointerId);
        }}
        onPointerMove={(e) => {
          if (!dragging.current || !containerRef.current) return;
          const c = containerRef.current.getBoundingClientRect();
          const frac = vertical
            ? ((e.clientX - c.left) / c.width - place.rect.x) / place.rect.w
            : ((e.clientY - c.top) / c.height - place.rect.y) / place.rect.h;
          resize(frac);
        }}
        onLostPointerCapture={() => { dragging.current = false; }}
        onPointerUp={() => {
          dragging.current = false;
        }}
      />
    </div>
  );
}
