import type { ActivityRun, Plan, PlanNode, SessionSummary } from "./api";

/** What the New session screen offers to pick up, each from real data. */
export interface ResumePicks {
  /** The most recently updated session other than the open draft. */
  latest?: SessionSummary;
  /** The session with the most sub-agents (delegate runs), other than `latest`. */
  busiest?: { session: SessionSummary; subAgents: number };
  /** A node of the plan with the most recent run, to look the plan up by. */
  planNode?: number;
}

export function resumePicks(
  sessions: SessionSummary[],
  runs: ActivityRun[],
  draftId: string | null,
): ResumePicks {
  const others = sessions
    .filter((session) => session.id !== draftId)
    .sort((a, b) => b.updated_at - a.updated_at);
  const latest = others[0];

  const subAgents = new Map<string, number>();
  for (const run of runs) {
    if (run.kind === "delegate") subAgents.set(run.chat, (subAgents.get(run.chat) ?? 0) + 1);
  }
  let busiest: ResumePicks["busiest"];
  for (const session of others) {
    const count = subAgents.get(session.id) ?? 0;
    if (session === latest || count === 0) continue;
    // `others` is newest first, so a tie keeps the more recent session.
    if (!busiest || count > busiest.subAgents) busiest = { session, subAgents: count };
  }

  let planRun: ActivityRun | undefined;
  for (const run of runs) {
    if (run.node == null) continue;
    if (!planRun || run.updated_at > planRun.updated_at) planRun = run;
  }
  return { latest, busiest, planNode: planRun?.node };
}

/** "9 of 11 done", the failed steps, and the next step still to run. */
export function planProgress(plan: Plan): {
  done: number;
  total: number;
  failed: PlanNode[];
  next?: PlanNode;
} {
  const nodes = [...plan.nodes].sort((a, b) => a.seq - b.seq);
  return {
    done: nodes.filter((node) => node.status === "done").length,
    total: nodes.length,
    failed: nodes.filter((node) => node.status === "failed"),
    next: nodes.find((node) => node.status !== "done" && node.status !== "failed" && node.status !== "cancelled"),
  };
}

const clock = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" });
const day = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short" });
const WEEK_MS = 7 * 24 * 60 * 60 * 1000;

/** "Today · 00:53", "This week", or "3 Dec" for a card's meta line. */
export function whenLabel(ms: number, now = new Date()): string | undefined {
  const at = new Date(ms);
  if (!(ms > 0) || !Number.isFinite(at.getTime())) return undefined;
  if (at.toDateString() === now.toDateString()) return `Today · ${clock.format(at)}`;
  if (now.getTime() - ms < WEEK_MS) return "This week";
  return day.format(at);
}
