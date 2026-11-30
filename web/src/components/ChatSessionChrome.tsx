import { useEffect, useState } from "react";
import { ArrowUpRight, FileOutput, History } from "lucide-react";

import { fetchSessions, type SessionSummary } from "@/lib/api";
import { recentChatSessions } from "@/lib/chatSessions";
import { snort } from "@/lib/chatMotion";
import { useHostInfo } from "@/lib/host";

export function ChatMark({ king = false }: { king?: boolean }) {
  return (
    <svg className={king ? "chat-king-sprite" : "size-5 shrink-0"} aria-hidden="true">
      <use href={king ? "#bydlak-zubr" : "#bydlak-mark"} />
    </svg>
  );
}

export function NewSessionHero() {
  const host = useHostInfo();
  return (
    <div className="chat-new-hero">
      <button type="button" className="chat-king" aria-label="Make the bison snort" data-keep-focus
        onClick={(event) => snort(event.currentTarget)}>
        <ChatMark king />
        <svg className="chat-crown" viewBox="0 0 48 34" aria-hidden="true">
          <path d="M3 29 1 7l12 10L24 1l11 16 12-10-2 22Z" />
          <circle cx="24" cy="21" r="3" />
        </svg>
        <span className="chat-king-stamp" aria-hidden="true">King of the wilderness</span>
      </button>
      <h1 className="wild-heading">What’s the job?</h1>
      {host?.workspace ? (
        <p>
          In <code>{host.workspace}</code>{host.branch && <> on <code>{host.branch}</code></>}.
          {" "}Type <kbd>/</kbd> for commands.
        </p>
      ) : (
        <p>Start a new session, or type <kbd>/</kbd> to browse commands.</p>
      )}
    </div>
  );
}

type HistoryState = { kind: "loading" | "error" } | { kind: "ready"; sessions: SessionSummary[] };
const updatedAt = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });

export function ResumeCards({
  active,
  draftId,
  onResume,
  onHistory,
}: {
  active: boolean;
  draftId: string | null;
  onResume?: (session: SessionSummary) => void;
  onHistory?: () => void;
}) {
  const [history, setHistory] = useState<HistoryState>({ kind: "loading" });
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (!active) return;
    let cancelled = false;
    fetchSessions().then(
      (sessions) => { if (!cancelled) setHistory({ kind: "ready", sessions }); },
      () => { if (!cancelled) setHistory({ kind: "error" }); },
    );
    return () => { cancelled = true; };
  }, [active, attempt]);

  const sessions = history.kind === "ready" ? recentChatSessions(history.sessions, draftId) : [];
  // First run: nothing to pick up, so no heading over an empty list.
  if (history.kind === "ready" && sessions.length === 0) return null;
  return (
    <section className="chat-resume" data-keep-focus aria-label="Recent sessions">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="font-semibold text-accent">Pick up where you left off</h2>
        {onHistory && (
          <button type="button" className="chat-quiet-action" onClick={onHistory}>
            <History size={14} /> All sessions
          </button>
        )}
      </div>
      {history.kind === "loading" && <p role="status" className="text-muted">Loading recent sessions…</p>}
      {history.kind === "error" && (
        <div className="flex flex-wrap items-center gap-2">
          <p role="status" className="text-muted">Recent sessions are unavailable.</p>
          <button type="button" className="chat-quiet-action" onClick={() => {
            setHistory({ kind: "loading" });
            setAttempt((n) => n + 1);
          }}>Retry</button>
        </div>
      )}
      {sessions.length > 0 && (
        <ul className="chat-resume-grid">
          {sessions.map((session) => {
            const title = session.title || session.id;
            const date = new Date(session.updated_at);
            return (
              <li key={session.id} className="min-w-0">
                <button type="button" disabled={!onResume} onClick={() => onResume?.(session)} title={title}
                  className="chat-resume-card" aria-label={`Resume ${title}`}>
                  <span className="flex min-w-0 items-center justify-between gap-2 text-accent">
                    <span className="font-mono text-[11px] uppercase">Resume</span>
                    <ArrowUpRight size={14} aria-hidden="true" />
                  </span>
                  <strong className="line-clamp-2 text-[14px] text-bright">{title}</strong>
                  {session.updated_at > 0 && Number.isFinite(date.getTime()) && (
                    <time className="text-[12px] text-muted" dateTime={date.toISOString()}>Updated {updatedAt.format(date)}</time>
                  )}
                </button>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}

const startedAt = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" });
const startedOn = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });

/** "started 14:02" today, "started 3 Dec 2026, 14:02" on an earlier day. */
function startedLabel(ms: number, now = new Date()): string {
  const at = new Date(ms);
  return `started ${at.toDateString() === now.toDateString() ? startedAt.format(at) : startedOn.format(at)}`;
}

/** When the session started, from the session list. Looked up again when the
 *  title changes, since a new session joins the list with its first prompt. */
function useSessionStart(sessionId: string | null | undefined, title: string): number | undefined {
  const [start, setStart] = useState<number>();
  useEffect(() => {
    setStart(undefined);
    if (!sessionId) return;
    let live = true;
    fetchSessions()
      .then((sessions) => { if (live) setStart(sessions.find((s) => s.id === sessionId)?.created_at); })
      .catch(() => {});
    return () => { live = false; };
  }, [sessionId, title]);
  return start;
}

export function ChatSessionHeader({
  title, status, scheduled, liveRuns, onExport, canExport, sessionId,
}: {
  title: string;
  status?: string;
  scheduled: number;
  liveRuns: number;
  onExport: () => void;
  canExport: boolean;
  sessionId?: string | null;
}) {
  const start = useSessionStart(sessionId, title);
  return (
    <header className="chat-session-header" data-keep-focus>
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[12px] font-semibold">
          <span className="text-accent">Session{start !== undefined && <> · {startedLabel(start)}</>}</span>
          {status && <span className="text-muted" role="status">{status}</span>}
        </div>
        <h1 className="truncate text-[22px] leading-[1.25] font-bold text-bright" title={title}>{title}</h1>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {(scheduled > 0 || liveRuns > 0) && (
          <span className="rounded-full border border-line px-2.5 py-1 text-[12px] text-muted">
            {[scheduled > 0 ? `${scheduled} scheduled` : "", liveRuns > 0 ? `${liveRuns} live runs` : ""].filter(Boolean).join(" · ")}
          </span>
        )}
        <button type="button" className="chat-quiet-action" onClick={onExport} disabled={!canExport}
          title={canExport ? "Put /canvas in the composer" : "Clear the composer to draft /canvas"}>
          <FileOutput size={15} /> Export <code>/canvas</code>
        </button>
      </div>
    </header>
  );
}
