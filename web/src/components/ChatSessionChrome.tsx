import { useEffect, useState, type ReactNode } from "react";
import { FileOutput, History } from "lucide-react";

import { fetchActivity, fetchPlan, fetchSessions, type Plan, type SessionSummary } from "@/lib/api";
import { planProgress, resumePicks, whenLabel, type ResumePicks } from "@/lib/chatSessions";
import { snort } from "@/lib/chatMotion";
import { useHostInfo } from "@/lib/host";
import { CheckEvidencePill } from "./CheckEvidencePanel";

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

type ResumeState =
  | { kind: "loading" | "error" }
  | { kind: "ready"; sessions: SessionSummary[]; picks: ResumePicks; plan?: Plan };

/** "Pick up where you left off": the latest plan, the latest session, and the
 *  session with the most sub-agents. A card whose data does not exist is left out. */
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
  const [state, setState] = useState<ResumeState>({ kind: "loading" });
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (!active) return;
    let cancelled = false;
    // Sessions are required; runs and the plan only add cards, so their
    // failure (or an older host without them) leaves those cards out.
    const runs = fetchActivity().then((a) => (Array.isArray(a?.runs) ? a.runs : []), () => []);
    fetchSessions().then(
      async (sessions) => {
        const picks = resumePicks(sessions, await runs, draftId);
        const plan = picks.planNode == null ? undefined : await fetchPlan(picks.planNode).then(
          (p) => (Array.isArray(p?.nodes) && p.nodes.length > 0 ? p : undefined),
          () => undefined,
        );
        if (!cancelled) setState({ kind: "ready", sessions, picks, plan });
      },
      () => { if (!cancelled) setState({ kind: "error" }); },
    );
    return () => { cancelled = true; };
  }, [active, attempt, draftId]);

  const cards: ReactNode[] = [];
  if (state.kind === "ready") {
    const { sessions, picks, plan } = state;
    if (plan) {
      const progress = planProgress(plan);
      const chat = plan.chat ? sessions.find((s) => s.id === plan.chat) : undefined;
      const failed = progress.failed[0];
      cards.push(
        <ResumeCard key="plan" meta={`Plan #${plan.plan} · ${progress.done} of ${progress.total} done`}
          title={plan.title || `Plan #${plan.plan}`}
          detail={failed
            ? `${progress.failed.length} failed step${progress.failed.length === 1 ? "" : "s"}: #${failed.node} ${failed.goal}`
            : progress.next ? `Next: #${progress.next.node} ${progress.next.goal}` : undefined}
          onOpen={chat && onResume ? () => onResume(chat) : undefined}
          label={chat ? `Open plan #${plan.plan} in its chat` : `Plan #${plan.plan}`} />,
      );
    }
    if (picks.latest) {
      const session = picks.latest;
      cards.push(
        <ResumeCard key="latest" meta={whenLabel(session.updated_at)} title={session.title || session.id}
          detail={session.model} onOpen={onResume && (() => onResume(session))} />,
      );
    }
    if (picks.busiest) {
      const { session, subAgents } = picks.busiest;
      cards.push(
        <ResumeCard key="busiest"
          meta={[whenLabel(session.updated_at), `${subAgents} sub-agent${subAgents === 1 ? "" : "s"}`].filter(Boolean).join(" · ")}
          title={session.title || session.id} detail={session.model} onOpen={onResume && (() => onResume(session))} />,
      );
    }
    // First run: nothing to pick up, so no heading over an empty list.
    if (cards.length === 0) return null;
  }
  return (
    <section className="chat-resume" data-keep-focus aria-label="Recent sessions">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="chat-resume-heading">Pick up where you left off</h2>
        {onHistory && (
          <button type="button" className="chat-quiet-action" onClick={onHistory}>
            <History size={14} /> All sessions
          </button>
        )}
      </div>
      {state.kind === "loading" && <p role="status" className="text-muted">Loading recent sessions…</p>}
      {state.kind === "error" && (
        <div className="flex flex-wrap items-center gap-2">
          <p role="status" className="text-muted">Recent sessions are unavailable.</p>
          <button type="button" className="chat-quiet-action" onClick={() => {
            setState({ kind: "loading" });
            setAttempt((n) => n + 1);
          }}>Retry</button>
        </div>
      )}
      {cards.length > 0 && <ul className="chat-resume-grid">{cards}</ul>}
    </section>
  );
}

function ResumeCard({ meta, title, detail, onOpen, label }: {
  meta?: string;
  title: string;
  detail?: string;
  onOpen?: () => void;
  label?: string;
}) {
  return (
    <li className="min-w-0">
      <button type="button" disabled={!onOpen} onClick={onOpen} title={title}
        className="chat-resume-card" aria-label={label ?? `Resume ${title}`}>
        {meta && <span className="chat-resume-meta">{meta}</span>}
        <strong className="chat-resume-title">{title}</strong>
        {detail && <span className="chat-resume-detail">{detail}</span>}
      </button>
    </li>
  );
}

const startedAt = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
const startedOn = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short", hourCycle: "h23" });

/** "started 14:02" today, "started 3 Dec 2026, 14:02" on an earlier day. */
function startedLabel(ms: number, now = new Date()): string {
  const at = new Date(ms);
  return `started ${at.toDateString() === now.toDateString() ? startedAt.format(at) : startedOn.format(at)}`;
}

type SessionFacts = Pick<SessionSummary, "model" | "created_at">;

/** The session's model and start time, from the session list. Looked up again
 *  when the title changes, since a new session joins the list with its first
 *  prompt. */
function useSessionFacts(sessionId: string | null | undefined, title: string): SessionFacts {
  const [facts, setFacts] = useState<SessionFacts>({});
  useEffect(() => {
    setFacts({});
    if (!sessionId) return;
    let live = true;
    fetchSessions()
      .then((sessions) => {
        const s = sessions.find((s) => s.id === sessionId);
        if (live && s) setFacts({ model: s.model, created_at: s.created_at });
      })
      .catch(() => {});
    return () => { live = false; };
  }, [sessionId, title]);
  return facts;
}

export function ChatSessionHeader({
  title, status, scheduled, liveRuns, onExport, canExport, sessionId, active, running,
}: {
  title: string;
  status?: string;
  scheduled: number;
  liveRuns: number;
  onExport: () => void;
  canExport: boolean;
  sessionId?: string | null;
  /** The tab is in view: the worktree check polls only then. */
  active: boolean;
  /** A turn is running: the worktree check re-reads when it starts or ends. */
  running: boolean;
}) {
  const { model, created_at: start } = useSessionFacts(sessionId, title);
  const host = useHostInfo();
  const facts = [
    model,
    start !== undefined ? startedLabel(start) : "",
    host?.workspace,
    host?.branch,
  ].filter(Boolean);
  return (
    <header className="chat-session-header" data-keep-focus>
      <div className="chat-session-heading">
        <h1 title={title}>{title}</h1>
        {(facts.length > 0 || status) && (
          <p className="chat-session-meta">
            {facts.join(" · ")}
            {status && <span role="status">{facts.length > 0 && " · "}{status}</span>}
          </p>
        )}
      </div>
      <div className="chat-session-actions">
        {(scheduled > 0 || liveRuns > 0) && (
          <span className="chat-session-runs">
            {[scheduled > 0 ? `${scheduled} scheduled` : "", liveRuns > 0 ? `${liveRuns} live runs` : ""].filter(Boolean).join(" · ")}
          </span>
        )}
        <CheckEvidencePill active={active} running={running} />
        <button type="button" className="chat-secondary-action" onClick={onExport} disabled={!canExport}
          title={canExport ? "Put /canvas in the composer" : "Clear the composer to draft /canvas"}>
          <FileOutput size={14} aria-hidden="true" /> Export
        </button>
      </div>
    </header>
  );
}
