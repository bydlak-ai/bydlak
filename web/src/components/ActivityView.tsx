import { Fragment, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { Link2, MessageSquare, Repeat, Square, X } from "lucide-react";
import { cancelPlanNode, fetchPlan, fetchSessions, stopRun, type Activity, type ActivityRun, type Plan, type PlanNode } from "@/lib/api";
import {
  conditionMet, conditionOutput, groupActivityRuns, isRunning, nodeStatus, planCounts, planOrder, runAttempt, runState,
  splitPlanTitle, summarizeRunGroup, timeAgo, useActivityFeed, watchFacts, type NodeStatus,
} from "@/lib/activity";
import { completionBurst } from "@/lib/chatMotion";
import "./projectView.css";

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

interface PlanDetails {
  nodes: Map<number, PlanNode>;
  /** Each plan once, whichever of its nodes it was fetched through. */
  plans: Plan[];
  /** The plan a node belongs to. */
  planOf: Map<number, number>;
}

function usePlanDetails(requests: string): PlanDetails | undefined {
  const [detail, setDetail] = useState<{ requests: string } & PlanDetails>({ requests: "", nodes: new Map(), plans: [], planOf: new Map() });
  useEffect(() => {
    if (!requests) return;
    let current = true;
    const ids = (JSON.parse(requests) as [number, unknown[]][]).map(([id]) => id);
    void Promise.allSettled(ids.map(async id => {
      const plan = await fetchPlan(id);
      if (!Array.isArray(plan?.nodes) || !plan.nodes.some(node => node?.node === id)) return undefined;
      return plan;
    })).then(results => {
      if (!current) return;
      const nodes = new Map<number, PlanNode>();
      const plans = new Map<number, Plan>();
      const planOf = new Map<number, number>();
      for (const result of results) {
        if (result.status !== "fulfilled" || !result.value) continue;
        const plan = result.value;
        const valid = plan.nodes.filter(node => Number.isSafeInteger(node?.node));
        for (const node of valid) {
          nodes.set(node.node, node);
          planOf.set(node.node, plan.plan);
        }
        if (Number.isSafeInteger(plan.plan) && !plans.has(plan.plan)) plans.set(plan.plan, { ...plan, nodes: valid });
      }
      setDetail({ requests, nodes, plans: [...plans.values()], planOf });
    });
    return () => { current = false; };
  }, [requests]);
  return detail.requests === requests ? detail : undefined;
}

/** Titles of listed sessions, refetched when the set of chats on the page changes. */
function useSessionTitles(chats: string): Map<string, string> {
  const [titles, setTitles] = useState<Map<string, string>>(() => new Map());
  useEffect(() => {
    if (!chats) return;
    let current = true;
    fetchSessions().then(sessions => {
      if (current && Array.isArray(sessions)) setTitles(new Map(sessions.filter(s => s?.title).map(s => [s.id, s.title])));
    }, () => {});
    return () => { current = false; };
  }, [chats]);
  return titles;
}

function Section({ title, action, children, className }: { title: string; action?: ReactNode; children: ReactNode; className?: string }) {
  return <section className={`project-section${className ? ` ${className}` : ""}`}>
    <div className="project-section-head"><h2>{title}</h2>{action}</div>
    {children}
  </section>;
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
  return `${run.kind === "scheduled" ? "Scheduled" : "Delegated"} run${run.node ? ` · step #${run.node}` : ""}`;
}

const GLYPH: Record<NodeStatus, string> = { done: "✓", failed: "✕", cancelled: "–", running: "●", blocked: "○", pending: "○" };

function Counts({ nodes }: { nodes: PlanNode[] }) {
  return <span className="project-plan-counts">{planCounts(nodes).map(({ status, count }, i) => <Fragment key={status}>
    {i > 0 && " · "}<span data-status={status}>{count} {status}</span>
  </Fragment>)}</span>;
}

function PlanBlock({ plan, seen, chatTitle, onOpenChat, onOpenPlan }: {
  plan: Plan;
  /** Each step's status as last rendered, kept by the view across plan reloads. */
  seen: Map<number, NodeStatus>;
  chatTitle?: string;
  onOpenChat: (chat: string) => void;
  onOpenPlan?: (node: number) => void;
}) {
  const nodes = planOrder(plan.nodes);
  const { title, source } = splitPlanTitle(plan.title || nodes[0]?.goal || "");
  // A step that turns done while Night watch is on screen gets one short
  // burst from its ✓; a step seen for the first time only records its status.
  const list = useRef<HTMLOListElement>(null);
  useEffect(() => {
    let finished: number | undefined;
    for (const node of nodes) {
      const was = seen.get(node.node), now = nodeStatus(node.status);
      if (was !== undefined && was !== "done" && now === "done") finished ??= node.node;
      seen.set(node.node, now);
    }
    if (finished !== undefined) completionBurst(list.current?.querySelector(`li[data-node="${finished}"] .project-plan-glyph`) ?? null);
  });
  if (nodes.length === 1) {
    const [node] = nodes;
    const body = <>
      <span className="project-plan-chevron" aria-hidden="true">›</span>
      <code>#{node.node}</code>
      <span className="project-plan-line">{plan.title || node.goal}</span>
      <Counts nodes={nodes} />
    </>;
    return onOpenPlan
      ? <button type="button" className="project-plan-single" title={`View plan #${plan.plan}`} onClick={() => onOpenPlan(node.node)}>{body}</button>
      : <div className="project-plan-single">{body}</div>;
  }
  const counts = planCounts(nodes).map(({ status, count }) => `${count} ${status}`).join(", ");
  return <article className="project-plan" aria-label={`Plan #${plan.plan}`}>
    <div className="project-plan-head">
      <span className="project-plan-from">plan #{plan.plan}{plan.chat && <> · from <button type="button" className="project-link" title={plan.chat}
        onClick={() => onOpenChat(plan.chat!)}>{chatTitle || "its chat"}</button></>}</span>
      <h3>{title}</h3>
      {source && <span className="project-plan-source">{source}</span>}
    </div>
    <div className="project-plan-status">
      <div className="project-plan-bar" role="img" aria-label={counts}>
        {nodes.map(node => <span key={node.node} data-status={nodeStatus(node.status)} />)}
      </div>
      <Counts nodes={nodes} />
    </div>
    <ol ref={list} className="project-plan-nodes">
      {nodes.map(node => {
        const status = nodeStatus(node.status);
        const outcome = status === "failed" || status === "cancelled"
          ? [status, node.outcome].filter(Boolean).join(" · ") : node.outcome;
        const body = <>
          <code>#{node.node}</code>
          <span className="project-plan-glyph" aria-hidden="true">{GLYPH[status]}</span>
          <span className="project-plan-line"><span className="sr-only">{status}: </span>{node.goal}</span>
          {outcome && <span className="project-plan-outcome">{outcome}</span>}
        </>;
        return <li key={node.node} data-node={node.node} data-status={status}>
          {onOpenPlan ? <button type="button" title={node.goal} onClick={() => onOpenPlan(node.node)}>{body}</button> : <div title={node.goal}>{body}</div>}
        </li>;
      })}
    </ol>
  </article>;
}

function StandingEmpty() {
  return <div className="project-empty">
    <p className="project-empty-title">Nothing standing.</p>
    <p>Obligations show up here when a chat or a plan schedules one, on deps or on a timer. Add one from any chat with <code>/recurring</code>.</p>
  </div>;
}

export function ActivityView({ onOpenChat, onOpenPlan, onBusy, active = true }: ActivityProps) {
  const feed = useActivityFeed();
  const activity = feed.status === "ready" ? feed.activity : undefined;
  const seenNodes = useRef(new Map<number, NodeStatus>());
  const running = activity?.runs.filter(isRunning).length;
  const busy = useRef(onBusy);
  busy.current = onBusy;
  useEffect(() => { busy.current?.(Boolean(running)); }, [running]);

  const plans = usePlanDetails(planRequests(active ? activity : undefined));
  const details = plans?.nodes;
  const chats = active && activity ? JSON.stringify([...new Set([
    ...activity.runs.map(run => run.chat),
    ...(plans?.plans.map(plan => plan.chat ?? "") ?? []),
  ].filter(Boolean))].sort()) : "";
  const titles = useSessionTitles(chats);
  const [inflight, setInflight] = useState(false);
  const [feedback, setFeedback] = useState<{ text: string; error?: boolean }>();
  const [cancelled, setCancelled] = useState<Set<number>>(() => new Set());
  const [stopping, setStopping] = useState<Set<string>>(() => new Set());
  const [allRuns, setAllRuns] = useState(false);
  const allRunsId = useId();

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
  const now = Date.now();
  const groups = activity ? groupActivityRuns(activity.runs, titles.size ? chat => titles.has(chat) : undefined)
    .map(group => ({ group, summary: summarizeRunGroup(group, titles, node => plans?.planOf.get(node), now) }))
    .sort((a, b) => b.summary.updated - a.summary.updated) : [];
  const shownPlans = [...(plans?.plans ?? [])].sort((a, b) => Number(a.nodes.length === 1) - Number(b.nodes.length === 1) || b.plan - a.plan);
  const planLink = (id: number) => details?.has(id) ? onOpenPlan : undefined;
  // Nothing scheduled and nothing ran: one section that says how to start.
  const quiet = activity !== undefined && standing?.length === 0 && activity.runs.length === 0;

  return (
    <div className="project-page">
      <header className="project-heading">
        <h1>Night watch</h1>
        {activity && standing && <p className="project-facts">{watchFacts(standing.length, activity.runs)}</p>}
      </header>
      {feedback && <p className="project-feedback" role={feedback.error ? "alert" : "status"}>{feedback.text}</p>}
      {!activity ? (
        <p className="project-message" role={feed.status === "unavailable" ? "alert" : "status"}>
          {feed.status === "unavailable" ? "Activity unavailable. Retrying while this window is visible." : "Loading activity…"}
        </p>
      ) : quiet ? (
        <Section title="Standing obligations" className="project-quiet"><StandingEmpty /></Section>
      ) : (
        <div className="project-watch-grid">
          {shownPlans.length > 0 && <Section title="Plans" className="project-plans">
            {shownPlans.map(plan => <PlanBlock key={plan.plan} plan={plan} seen={seenNodes.current} chatTitle={plan.chat ? titles.get(plan.chat) : undefined}
              onOpenChat={onOpenChat} onOpenPlan={onOpenPlan} />)}
          </Section>}
          <div className="project-side">
            <Section title="Standing obligations">
              {standing?.length === 0 ? <StandingEmpty /> : <ul className="project-obligations">
                {standing?.map(task => {
                  const detail = details?.get(task.node);
                  return <li className="project-obligation" key={task.node}>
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
                  </li>;
                })}
              </ul>}
            </Section>
            <Section title="Recent runs" action={activity.runs.length > 0 &&
              <button type="button" className="project-all-runs" aria-expanded={allRuns} aria-controls={allRunsId} onClick={() => setAllRuns(open => !open)}>
                All {activity.runs.length} {activity.runs.length === 1 ? "run" : "runs"} <span aria-hidden="true">{allRuns ? "⌄" : "›"}</span>
              </button>}>
              {activity.runs.length === 0 ? <p className="project-message">No recent runs.</p> : <>
                <ul className="project-runs">
                  {groups.map(({ group: [first], summary }) => <li key={first.id}>
                    <button type="button" className="project-run" title={`Open owning chat ${first.chat}`} onClick={() => onOpenChat(first.chat)}>
                      <span className="project-run-text">
                        <span className="project-run-title">{summary.title}</span>
                        <span className="project-run-meta">{summary.meta}</span>
                      </span>
                      <span className="project-run-state" data-state={summary.state}>
                        {summary.state === "live" && <span className="project-ember ember" aria-hidden="true" />}{summary.state}
                      </span>
                    </button>
                  </li>)}
                </ul>
                {allRuns && <ul className="project-raw" id={allRunsId} aria-label="Every run">
                  {activity.runs.map(run => {
                    const detail = details?.get(run.node ?? 0);
                    const attempt = runAttempt(run, detail);
                    const state = runState(run, detail);
                    const recurring = !run.stale && standing?.some(task => task.node === run.node && task.when?.startsWith("every ")) === true;
                    return <li key={run.id} className="project-raw-row">
                      <div className="project-row">
                        <span className="project-chip" data-state={state}>{state}</span>
                        {run.chat ? <button type="button" className="project-link" title={`Open owning chat ${run.chat}`} onClick={() => onOpenChat(run.chat)}>{runLabel(run)}</button> : <span>{runLabel(run)}</span>}
                        <span className="project-meta" title={run.id}>{timeAgo(run.updated_at, now)}</span>
                        <div className="project-actions">
                          {run.active ? <button type="button" className="project-action" disabled={inflight} onClick={() => stop(run, recurring)} aria-label={`Stop run ${run.id}`} title="Stop run"><Square size={13} /></button>
                          : recurring && run.node && <button type="button" className="project-action" disabled={inflight} onClick={() => void perform(() => cancel(run.node!))} aria-label={`Cancel recurring schedule for ${run.id}`} title="Cancel recurring schedule"><Repeat size={14} /></button>}
                        </div>
                      </div>
                      {attempt?.outcome && <p className="project-meta project-verbatim">{attempt.outcome}</p>}
                      {stopping.has(run.id) && <p className="project-meta">Stop requested</p>}
                    </li>;
                  })}
                </ul>}
              </>}
            </Section>
          </div>
        </div>
      )}
    </div>
  );
}
