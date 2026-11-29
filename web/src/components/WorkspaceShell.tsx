import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  Activity, ChevronRight, Clock, Columns2, FolderTree, Globe, PanelLeft, Plus, Rows2,
  Search, Settings, SquareTerminal, X, type LucideIcon,
} from "lucide-react";
import { fetchActivity, fetchSessions, type ActivityRun, type SessionSummary } from "../lib/api";
import { useHostInfo } from "../lib/host";
import { updateHostSettings, useHostPreferences } from "../lib/hostSettings";
import type { SplitDir } from "../lib/layout";
import { groupSessions } from "../lib/shellSessions";
import { useDocumentVisible } from "../lib/useDocumentVisible";
import { useMediaQuery } from "../lib/useMediaQuery";
import { ThemePicker } from "./ThemePicker";
import "./workspaceShell.css";

interface ShellActions {
  newSession: () => void;
  /** The landing screen: an unused New session tab, or a new one. */
  home: () => void;
  session: (session: SessionSummary) => void;
  run: (session: SessionSummary) => void;
  project: () => void;
  files: () => void;
  terminal: () => void;
  browser: () => void;
  history: () => void;
  settings: () => void;
  split: (dir: SplitDir) => void;
  pane: (pane: number) => void;
}

function ShellButton({ label, icon: Icon, onClick, expanded, current }: {
  label: string;
  icon: LucideIcon;
  onClick: () => void;
  expanded?: boolean;
  current?: boolean;
}) {
  return (
    <button type="button" className="shell-button" aria-label={label} title={label}
      aria-current={current || undefined} aria-expanded={expanded}
      aria-controls={expanded === undefined ? undefined : "shell-sessions"} onClick={onClick}>
      <Icon size={17} aria-hidden="true" />
    </button>
  );
}

function useSessionDirectory(active: boolean) {
  const [sessions, setSessions] = useState<SessionSummary[] | null>(null);
  const [runs, setRuns] = useState<ActivityRun[]>([]);
  const [error, setError] = useState(false);
  const [generation, retry] = useState(0);
  const visible = useDocumentVisible();
  useEffect(() => {
    if (!active || !visible) return;
    let alive = true;
    let timer: number;
    function load() {
      void Promise.allSettled([
        fetchSessions().then((items) => {
          if (alive) { setSessions(items); setError(false); }
        }, () => { if (alive) setError(true); }),
        fetchActivity().then((activity) => { if (alive) setRuns(activity.runs ?? []); },
          () => { if (alive) setRuns([]); }),
      ]).then(() => { if (alive) timer = window.setTimeout(load, 5000); });
    }
    load();
    return () => { alive = false; window.clearTimeout(timer); };
  }, [active, visible, generation]);
  return { sessions, runs, error, retry: () => retry((n) => n + 1) };
}

const modKey = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform) ? "⌘" : "Ctrl ";

export function WorkspaceShell({
  children, titleTabs, actions, activeSession, openSessions, busySessions, activeTool, panes, focusedPane, narrow,
}: {
  children: ReactNode;
  titleTabs: ReactNode;
  actions: ShellActions;
  activeSession: string | null;
  openSessions: ReadonlySet<string>;
  busySessions: ReadonlySet<string>;
  activeTool?: "project" | "files" | "terminal" | "browser" | "history" | "settings" | "run";
  panes: { id: number; title: string }[];
  focusedPane: number;
  narrow: boolean;
}) {
  const overlay = useMediaQuery("(max-width: 899px)");
  const [desktopPreference, setDesktopPreference] = useState<boolean>();
  const [drawer, setDrawer] = useState(false);
  const [query, setQuery] = useState("");
  // Sub-agents fold under their session; a filter shows every match.
  const [openHerds, setOpenHerds] = useState<ReadonlySet<string>>(() => new Set());
  const showHerds = query.trim() !== "";
  function toggleHerd(id: string) {
    setOpenHerds((open) => {
      const next = new Set(open);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  }
  const desktopDefault = activeTool !== "settings" && activeTool !== "terminal" && activeTool !== "browser" && activeTool !== "run";
  const showSessions = overlay ? drawer : (desktopPreference ?? desktopDefault);
  const { sessions, runs, error, retry } = useSessionDirectory(showSessions);
  const groups = groupSessions(sessions ?? [], runs, busySessions, query);
  const hostInfo = useHostInfo();
  const runIds = new Set(runs.map((run) => run.id));
  const search = useRef<HTMLInputElement>(null);
  const sidebar = useRef<HTMLElement>(null);
  const rail = useRef<HTMLElement>(null);
  const searchRequested = useRef(false);
  const drawerTrigger = useRef<HTMLElement | null>(null);
  const { focus, host, saving, saveError } = useHostPreferences();

  function closeSessions(restoreFocus: boolean) {
    if (overlay) setDrawer(false);
    else setDesktopPreference(false);
    if (restoreFocus) (drawerTrigger.current ?? rail.current?.querySelector("button"))?.focus();
  }

  function openSearch() {
    drawerTrigger.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    if (showSessions) search.current?.focus();
    else {
      searchRequested.current = true;
      if (overlay) setDrawer(true);
      else setDesktopPreference(true);
    }
  }

  useEffect(() => {
    if (showSessions && searchRequested.current) {
      searchRequested.current = false;
      search.current?.focus();
    }
  }, [showSessions]);

  useEffect(() => {
    function shortcut(event: KeyboardEvent) {
      if (event.defaultPrevented || event.isComposing) return;
      const insideSidebar = sidebar.current?.contains(document.activeElement);
      if (event.key === "Escape" && showSessions && (insideSidebar || overlay)) {
        event.preventDefault();
        closeSessions(true);
      } else if ((event.metaKey || event.ctrlKey) && !event.altKey && !event.shiftKey && !event.repeat) {
        if (event.key.toLowerCase() === "k") {
          event.preventDefault();
          openSearch();
        } else if (event.key.toLowerCase() === "b") {
          event.preventDefault();
          if (showSessions) closeSessions(Boolean(insideSidebar));
          else openSearch();
        }
      }
    }
    window.addEventListener("keydown", shortcut);
    return () => window.removeEventListener("keydown", shortcut);
  });

  function navigate(action: () => void, restoreFocus = false) {
    if (overlay && drawer) closeSessions(restoreFocus);
    action();
  }

  function chatOrRun(session: SessionSummary) {
    if (runIds.has(session.id)) navigate(() => actions.run(session), true);
    else navigate(() => actions.session(session));
  }

  return (
    <div className="workspace-shell">
      <header className="shell-title">
        <button type="button" className="shell-brand" title="Home: start a new session" aria-label="Bydlak home"
          onClick={() => navigate(actions.home)}>
          <svg width="25" height="25" aria-hidden="true"><use href="#bydlak-mark" /></svg>
          <span>BYDLAK</span>
        </button>
        {narrow && panes.length > 1 && (
          <select className="shell-pane-picker" aria-label="Active pane" value={focusedPane}
            onChange={(event) => actions.pane(Number(event.target.value))}>
            {panes.map(({ id, title }, index) => <option key={id} value={id}>{index + 1}: {title}</option>)}
          </select>
        )}
        {!narrow && <div className="shell-title-tabs">{titleTabs}</div>}
        <div className="shell-title-actions">
          {narrow ? <ShellButton label="Search sessions" icon={Search} onClick={openSearch} />
            : <button type="button" className="shell-jump" aria-label="Search sessions" aria-keyshortcuts="Meta+K Control+K" onClick={openSearch}>
              <Search size={14} aria-hidden="true" /><span>Search sessions…</span><kbd>{modKey}K</kbd>
            </button>}
          {!narrow && <>
            <ShellButton label="Split pane right" icon={Columns2} onClick={() => navigate(() => actions.split("right"))} />
            <ShellButton label="Split pane down" icon={Rows2} onClick={() => navigate(() => actions.split("down"))} />
          </>}
          <ThemePicker />
        </div>
      </header>
      <div className="shell-body">
        <nav className="shell-rail" aria-label="Workspace" ref={rail}>
          <ShellButton label={showSessions ? "Hide sessions" : "Show sessions"} icon={PanelLeft} expanded={showSessions}
            onClick={() => showSessions ? closeSessions(false) : openSearch()} />
          <span className="shell-rail-rule" />
          <ShellButton label="Project" icon={Activity} current={activeTool === "project"} onClick={() => navigate(actions.project)} />
          <ShellButton label="Files" icon={FolderTree} current={activeTool === "files"} onClick={() => navigate(actions.files)} />
          <ShellButton label="Terminal" icon={SquareTerminal} current={activeTool === "terminal"} onClick={() => navigate(actions.terminal)} />
          <ShellButton label="Browser" icon={Globe} current={activeTool === "browser"} onClick={() => navigate(actions.browser)} />
          <span className="shell-rail-spacer" />
          <ShellButton label="Settings" icon={Settings} current={activeTool === "settings"} onClick={() => navigate(actions.settings)} />
        </nav>
        <aside ref={sidebar} id="shell-sessions" aria-labelledby="shell-sessions-heading" className="shell-sessions" hidden={!showSessions}>
          <div className="shell-sessions-header">
            <h2 id="shell-sessions-heading">Sessions</h2>
            <ShellButton label="New session" icon={Plus} onClick={() => navigate(actions.newSession)} />
            {overlay && <ShellButton label="Close sessions sidebar" icon={X} onClick={() => closeSessions(true)} />}
          </div>
          <label className="shell-search">
            <Search size={14} aria-hidden="true" />
            <input ref={search} aria-label="Filter sessions" placeholder="Filter sessions…" value={query}
              onChange={(event) => setQuery(event.target.value)} />
          </label>
          <div className="shell-sessions-list" aria-label="Session directory">
            {error && <div className="shell-session-message" role="status">
              {sessions ? "Could not refresh sessions." : "Sessions unavailable."} <button type="button" onClick={retry}>Retry</button>
            </div>}
            {!error && sessions === null && <p className="shell-session-message" role="status">Loading sessions…</p>}
            {sessions && !groups.some((group) => group.rows.length) && !error && <p className="shell-session-message">
              {query.trim() ? "No matching sessions." : "No saved sessions yet. A session is saved once you send its first message."}
            </p>}
            {groups.map(({ label, rows }) => rows.length > 0 && (
              <section key={label} className="shell-session-group">
                <h3>{label}</h3>
                <ul>
                  {rows.map(({ session, depth, live, ancestors, herd, liveHerd }) => {
                    if (!showHerds && ancestors.some((id) => !openHerds.has(id))) return null;
                    const herdOpen = showHerds || openHerds.has(session.id);
                    return (
                    <li key={session.id} style={{ marginInlineStart: Math.min(depth, 3) * 10 }} data-nested={depth > 0 || undefined}>
                      <button type="button" className="shell-session" aria-current={activeSession === session.id || undefined}
                        onClick={() => chatOrRun(session)} title={session.title || session.id}>
                        {depth > 0 ? <svg className="shell-herd" width="17" height="14" aria-hidden="true"><use href="#bydlak-zubr" /></svg>
                          : <span className="shell-session-dot" data-state={live ? "live" : "saved"} aria-hidden="true" />}
                        <span className="shell-session-text">
                          <span className="shell-session-name">{session.title || session.id}</span>
                          {session.model && <span className="shell-session-meta">{session.model}</span>}
                        </span>
                        {live && <span className="shell-session-live">live</span>}
                        {openSessions.has(session.id) && <span className="shell-session-open">open</span>}
                      </button>
                      {herd > 0 && !showHerds && (
                        <button type="button" className="shell-herd-toggle" aria-expanded={herdOpen}
                          onClick={() => toggleHerd(session.id)}>
                          <ChevronRight size={12} aria-hidden="true" />
                          {herd} sub-agent{herd === 1 ? "" : "s"}
                          {liveHerd > 0 && <span className="shell-session-live">{liveHerd} live</span>}
                        </button>
                      )}
                    </li>
                    );
                  })}
                </ul>
              </section>
            ))}
          </div>
          <button type="button" className="shell-history" onClick={() => navigate(actions.history, true)}><Clock size={14} aria-hidden="true" /> All sessions</button>
        </aside>
        {overlay && drawer && <div aria-hidden="true" className="shell-backdrop" onClick={() => closeSessions(true)} />}
        <main className="shell-workspace" aria-label="Open workspace" inert={overlay && drawer}>{children}</main>
      </div>
      <footer className="shell-status" aria-label="Workspace status">
        <span className="shell-origin" title={window.location.origin}>{window.location.host || window.location.origin}</span>
        {hostInfo?.branch && <span className="shell-branch" title={hostInfo.workspace ? `${hostInfo.workspace} on ${hostInfo.branch}` : undefined}>{hostInfo.branch}</span>}
        {busySessions.size > 0 && <span>{busySessions.size} live {busySessions.size === 1 ? "chat" : "chats"}</span>}
        {focus && (host ? <button type="button" className="shell-focus" aria-label="Turn off Focus mode" disabled={saving}
          onClick={() => { void updateHostSettings({ focus: false }); }}>focus</button> : <span className="shell-focus">focus</span>)}
        {saveError && <span role="status">Could not save preferences</span>}
        {hostInfo?.version && <span className="shell-version">bydlak {hostInfo.version}</span>}
      </footer>
    </div>
  );
}
