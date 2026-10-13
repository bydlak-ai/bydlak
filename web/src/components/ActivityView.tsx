import { Fragment, useEffect, useRef, useState, type ReactNode } from "react";
import { Link2, MessageSquare, Repeat, Square, X } from "lucide-react";
import { cancelPlanNode, fetchPlan, stopRun, type Activity, type ActivityRun, type PlanNode } from "@/lib/api";
import { conditionMet, conditionOutput, groupActivityRuns, isRunning, runAttempt, runState, useActivityFeed } from "@/lib/activity";
import "./projectView.css";
import { HeadingStops } from "./HeadingStops";

interface ActivityProps {
  onOpenChat: (chat: string) => void;
  onOpenPlan?: (node: number) => void;
  onBusy?: (busy: boolean) => void;
  active?: boolean;
}

function planRequests(activity: Activity | undefined): string {
  if (!activity) return "";
  const nodes = new Map<number, unknown[]>();
  for (const task of activity.standing) nodes.set(task.node, [task.status, task.outcome]);
  for (const run of activity.runs) {
    if (!run.node) continue;
    if (!nodes.has(run.node)) nodes.set(run.node, []);
    nodes.get(run.node)?.push(run.id, run.active, run.stale, run.updated_at);
  }
  return JSON.stringify([...nodes]);
}

function usePlanDetails(requests: string) {
  const [detail, setDetail] = useState<{ requests: string; nodes: Map<number, PlanNode> }>({ requests: "", nodes: new Map() });
  useEffect(() => {
    if (!requests) return;
    let current = true;
    const ids = (JSON.parse(requests) as [number, unknown[]][]).map(([id]) => id);
    void Promise.allSettled(ids.map(async id => {
      const plan = await fetchPlan(id);
      if (!Array.isArray(plan?.nodes) || !plan.nodes.some(node => node?.node === id)) return [];
      return plan.nodes;
    })).then(results => {
      if (!current) return;
      const nodes = new Map<number, PlanNode>();
      for (const result of results) {
        if (result.status !== "fulfilled") continue;
        for (const node of result.value) if (Number.isSafeInteger(node?.node)) nodes.set(node.node, node);
      }
      setDetail({ requests, nodes });
    });
    return () => { current = false; };
  }, [requests]);
  return detail.requests === requests ? detail.nodes : undefined;
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return <section className="project-section"><h2>{title}</h2>{children}</section>;
}

function NodeRef({ node, children, open }: { node: number; children?: ReactNode; open?: (node: number) => void }) {
  return open ? <button className="project-ref" type="button" title={`View plan for #${node}`} onClick={() => open(node)}>{children ?? `#${node}`}</button>
    : <span className="project-ref">{children ?? `#${node}`}</span>;
}

function Goal({ text, open, known }: { text: string; open?: (node: number) => void; known?: Map<number, PlanNode> }) {
  return <p className="project-verbatim">{text.split(/(#\d+\b)/).map((part, i) => {
    const id = i % 2 ? Number(part.slice(1)) : 0;
    return id && known?.has(id) ? <NodeRef key={i} node={id} open={open}>{part}</NodeRef>
      : <Fragment key={i}>{part}</Fragment>;
  })}</p>;
}

function runLabel(run: ActivityRun) {
  return `${run.kind === "scheduled" ? "Scheduled" : "Delegated"} run${run.node ? ` · node #${run.node}` : ""}`;
}

export function ActivityView({ onOpenChat, onOpenPlan, onBusy, active = true }: ActivityProps) {
  const feed = useActivityFeed();
  const activity = feed.status === "ready" ? feed.activity : undefined;
  const running = activity?.runs.filter(isRunning).length;
  const busy = useRef(onBusy);
  busy.current = onBusy;
  useEffect(() => { busy.current?.(Boolean(running)); }, [running]);

  const details = usePlanDetails(planRequests(active ? activity : undefined));
  const [inflight, setInflight] = useState(false);
  const [feedback, setFeedback] = useState<{ text: string; error?: boolean }>();
  const [cancelled, setCancelled] = useState<Set<number>>(() => new Set());
  const [stopping, setStopping] = useState<Set<string>>(() => new Set());

  useEffect(() => {
    if (!activity) return;
    setCancelled(previous => previous.size ? new Set([...previous].filter(id => activity.standing.some(task => task.node === id))) : previous);
    setStopping(previous => previous.size ? new Set([...previous].filter(id => activity.runs.some(run => run.id === id && run.active))) : previous);
  }, [activity]);

  async function cancel(node: number) {
    try {
      await cancelPlanNode(node);
      setCancelled(previous => new Set(previous).add(node));
      setFeedback({ text: `Schedule #${node} cancelled.` });
    } catch (error) {
      setFeedback({ text: `Could not cancel #${node}: ${error instanceof Error ? error.message : String(error)}`, error: true });
    }
  }

  async function perform(action: () => Promise<void>) {
    setInflight(true);
    setFeedback(undefined);
    try { await action(); }
    finally { setInflight(false); }
  }

  function stop(run: ActivityRun, recurring: boolean) {
    void perform(async () => {
      try {
        await stopRun(run.id);
      } catch (error) {
        setFeedback({ text: `Could not stop ${run.id}: ${error instanceof Error ? error.message : String(error)}`, error: true });
        return;
      }
      setStopping(previous => new Set(previous).add(run.id));
      setFeedback({ text: `Stop requested for ${run.id}. Waiting for the host to report its state.` });
      if (run.node && recurring && window.confirm(`Also cancel the recurring schedule (node #${run.node}) so no new runs spawn?`)) {
        await cancel(run.node);
      }
    });
  }

  const standing = activity?.standing.filter(task => !cancelled.has(task.node));
  const groups = activity ? groupActivityRuns(activity.runs) : [];
  const planLink = (id: number) => details?.has(id) ? onOpenPlan : undefined;
  // Nothing scheduled and nothing ran: say so plainly, and say how to get started,
  // instead of shouting "0 STANDING. 0 RUNNING." over two empty columns.
  const quiet = activity !== undefined && standing?.length === 0 && activity.runs.length === 0;

  return (
    <div className="project-page">
      <header className="project-heading">
        <p className="project-kicker">Night watch · standing obligations</p>
        <h1><HeadingStops text={quiet ? "All quiet." : standing ? `${standing.length} standing. ${running} running.` : "Night watch."} /></h1>
        <p>{quiet ? "Nothing is scheduled on this host, and no agent has run on its own yet."
          : "Scheduled obligations and recent agent runs from this host."}</p>
      </header>
      {feedback && <p className="project-feedback" role={feedback.error ? "alert" : "status"}>{feedback.text}</p>}
      {!activity ? (
        <p className="project-message" role={feed.status === "unavailable" ? "alert" : "status"}>
          {feed.status === "unavailable" ? "Activity unavailable. Retrying while this window is visible." : "Loading activity…"}
        </p>
      ) : quiet ? (
        <div className="project-empty">
          <svg className="project-empty-zubr" aria-hidden="true"><use href="#bydlak-zubr" /></svg>
          <p>A standing obligation is work that runs without you: on a timer, or when other work finishes. Start one from any session:</p>
          <ul>
            <li><code>/recurring</code> runs something on a schedule until you cancel it.</li>
            <li><code>/goal</code> pursues an outcome; when it outlives the session, it plants the follow-up work here.</li>
          </ul>
          <p>Each one shows up here with its runs, and you can open or cancel it.</p>
        </div>
      ) : (
        <div className="project-watch-grid">
          <Section title="Standing obligations">
            {standing?.length === 0 && <p className="project-message">No standing obligations.</p>}
            {standing?.map(task => {
              const detail = details?.get(task.node);
              return <article className="project-card" key={task.node}>
                <div className="project-row">
                  <NodeRef node={task.node} open={planLink(task.node)} />
                  {task.when && <span className="project-chip">{task.when === "on deps" ? <Link2 size={12} aria-hidden="true" /> : <Repeat size={12} aria-hidden="true" />}{task.when}</span>}
                  <span className="project-chip" data-state={task.status}>{task.status}</span>
                  {conditionMet(task.outcome) && <span className="project-chip project-condition" title="Its check passed, so the work ran.">condition met</span>}
                  <div className="project-actions">
                    {task.chat && <button type="button" className="project-action" onClick={() => onOpenChat(task.chat!)} aria-label={`Open owning chat for #${task.node}`} title="Open owning chat"><MessageSquare size={15} /></button>}
                    <button type="button" className="project-action" disabled={inflight} onClick={() => void perform(() => cancel(task.node))} aria-label={`Cancel schedule #${task.node}`} title="Cancel schedule"><X size={15} /></button>
                  </div>
                </div>
                <Goal text={task.goal} known={details} open={onOpenPlan} />
                {detail?.cond && <p className="project-meta">Condition <code>{detail.cond}</code></p>}
                {detail?.check && <p className="project-meta">Check <span className="project-verbatim">{detail.check}</span></p>}
                {conditionMet(task.outcome)
                  ? conditionOutput(task.outcome) && <p className="project-meta">Check output <span className="project-verbatim">{conditionOutput(task.outcome)}</span></p>
                  : task.outcome && <p className="project-meta project-verbatim">{task.outcome}</p>}
              </article>;
            })}
          </Section>
          <Section title="Recent runs">
            {activity.runs.length === 0 ? <p className="project-message">No recent runs.</p> : <>
              {groups.map(group => {
                const [first] = group;
                const live = group.filter(isRunning).length;
                return <article key={first.id} className="project-card">
                  <div className="project-row">
                    <span className="project-dot" data-running={live > 0} aria-hidden="true" />
                    {first.node && <NodeRef node={first.node} open={planLink(first.node)}>node #{first.node}</NodeRef>}
                    <span>{first.kind === "scheduled" ? "Scheduled" : "Delegated"}</span>
                    {first.chat && <button className="project-link" type="button" onClick={() => onOpenChat(first.chat)}>Open owning chat</button>}
                  </div>
                  <ul className="project-run-strip" aria-label={`${runLabel(first)} history by last update, oldest first`}>
                    {[...group].sort((a, b) => a.updated_at - b.updated_at).map(run => {
                      const state = runState(run, details?.get(run.node ?? 0));
                      return <li key={run.id} className="project-slot" data-state={state} title={`${run.id}: ${state}`}>
                        <span className="sr-only">{run.id}: {state}</span>
                      </li>;
                    })}
                  </ul>
                  <p className="project-meta">{group.length} {group.length === 1 ? "run" : "runs"}{live > 0 ? ` · ${live} running` : ""}</p>
                </article>;
              })}
              <div className="project-card project-raw">
                <h3>Every run</h3>
                <ul>
                  {activity.runs.map(run => {
                    const detail = details?.get(run.node ?? 0);
                    const attempt = runAttempt(run, detail);
                    const state = runState(run, detail);
                    const recurring = !run.stale && standing?.some(task => task.node === run.node && task.when?.startsWith("every ")) === true;
                    return <li key={run.id} className="project-raw-row">
                      <div className="project-row">
                        <span className="project-chip" data-state={state}>{state}</span>
                        {run.chat ? <button type="button" className="project-link" title="Open owning chat" onClick={() => onOpenChat(run.chat)}>{runLabel(run)}</button> : <span>{runLabel(run)}</span>}
                        <div className="project-actions">
                          {run.active ? <button type="button" className="project-action" disabled={inflight} onClick={() => stop(run, recurring)} aria-label={`Stop run ${run.id}`} title="Stop run"><Square size={13} /></button>
                          : recurring && run.node && <button type="button" className="project-action" disabled={inflight} onClick={() => void perform(() => cancel(run.node!))} aria-label={`Cancel recurring schedule for ${run.id}`} title="Cancel recurring schedule"><Repeat size={14} /></button>}
                        </div>
                      </div>
                      <p className="project-meta"><code>{run.id}</code> · Updated {new Date(run.updated_at).toLocaleString()}</p>
                      {attempt?.outcome && <p className="project-meta project-verbatim">{attempt.outcome}</p>}
                      {stopping.has(run.id) && <p className="project-meta">Stop requested</p>}
                    </li>;
                  })}
                </ul>
              </div>
            </>}
          </Section>
        </div>
      )}
    </div>
  );
}
