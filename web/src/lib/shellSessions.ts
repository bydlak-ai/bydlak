import type { ActivityRun, SessionSummary } from "./api";

export interface SessionRow {
  kind: "session";
  session: SessionSummary;
  depth: number;
  live: boolean;
  /** Ids of the sessions this one is nested under, outermost first. */
  ancestors: string[];
  /** Sub-agent rows nested under this one, at any depth. */
  herd: number;
  /** How many of those are live. */
  liveHerd: number;
  /** The run this row stands for when it has no saved session of its own. */
  run?: ActivityRun;
}

/** Scheduled runs whose owning chat is gone, folded into one row per plan. */
export interface PlanRow {
  kind: "plan";
  key: string;
  plan?: number;
  /** The runs to list when unfolded, newest first: all of them, or the ones a filter matched. */
  runs: ActivityRun[];
  /** Every run in the fold, matched or not. */
  total: number;
  live: boolean;
  updated_at: number;
}

export type ShellRow = SessionRow | PlanRow;

/** "Scheduled runs · step #205": the plan step the runs were for (Night watch shows it inside its plan). */
export function planLabel(plan?: number) {
  return plan === undefined ? "Scheduled runs" : `Scheduled runs · step #${plan}`;
}

type Group = "Live" | "Today" | "This week" | "Older";

export function groupSessions(
  sessions: readonly SessionSummary[],
  runs: readonly ActivityRun[],
  busySessions: ReadonlySet<string>,
  query: string,
  now = new Date(),
) {
  const byId = new Map(sessions.map((session) => [session.id, session]));
  const live = new Set(busySessions);
  const owners = new Map<string, string>();
  const unsaved = new Map<string, ActivityRun>();
  for (const run of runs) {
    if (run.active) live.add(run.id);
    if (!byId.has(run.id)) {
      unsaved.set(run.id, run);
      byId.set(run.id, { id: run.id, title: runTitle(run), updated_at: run.updated_at });
    }
  }
  // A scheduled run whose chat is gone never gets a row of its own: it folds under its plan.
  const folds = new Map<string, ActivityRun[]>();
  for (const run of runs) {
    if (run.kind !== "scheduled" || !unsaved.has(run.id) || byId.has(run.chat)) continue;
    const key = run.node === undefined ? `chat:${run.chat}` : `plan:${run.node}`;
    folds.set(key, [...folds.get(key) ?? [], run]);
  }
  for (const folded of folds.values()) for (const run of folded) { byId.delete(run.id); unsaved.delete(run.id); }
  for (const run of runs) {
    if (run.id !== run.chat && byId.has(run.id) && byId.has(run.chat)) owners.set(run.id, run.chat);
  }
  const today = startOfDay(now);
  const week = new Date(today);
  week.setDate(week.getDate() - 6);
  const ordered = [...byId.values()].sort((a, b) => b.updated_at - a.updated_at);
  const children = new Map<string, SessionSummary[]>();
  for (const session of ordered) {
    const owner = owners.get(session.id);
    if (!owner) continue;
    const siblings = children.get(owner) ?? [];
    siblings.push(session);
    children.set(owner, siblings);
  }
  const q = query.trim().toLowerCase();
  const groups = new Map<Group, { at: number; rows: ShellRow[] }[]>([["Live", []], ["Today", []], ["This week", []], ["Older", []]]);
  function place(at: number, newest: number, live: boolean, rows: ShellRow[]) {
    const group = live ? "Live" : newest >= +today ? "Today" : newest >= +week ? "This week" : "Older";
    groups.get(group)?.push({ at, rows });
  }
  const seen = new Set<string>();
  function collect(session: SessionSummary, ancestors: string[]): SessionRow[] {
    if (seen.has(session.id)) return [];
    seen.add(session.id);
    const inner = [...ancestors, session.id];
    const descendants = children.get(session.id)?.flatMap((child) => collect(child, inner)) ?? [];
    if (descendants.length === 0 && !session.title.toLowerCase().includes(q) && !session.id.toLowerCase().includes(q)) return [];
    return [{
      kind: "session", session, depth: ancestors.length, live: live.has(session.id), ancestors,
      herd: descendants.length, liveHerd: descendants.filter((row) => row.live).length,
      ...(unsaved.has(session.id) && { run: unsaved.get(session.id) }),
    }, ...descendants];
  }
  function add(session: SessionSummary) {
    const rows = collect(session, []);
    if (!rows.length) return;
    place(session.updated_at, Math.max(...rows.map((row) => row.session.updated_at)), rows.some((row) => row.live), rows);
  }
  for (const session of ordered) if (!owners.has(session.id)) add(session);
  for (const session of ordered) add(session);
  for (const [key, folded] of folds) {
    folded.sort((a, b) => b.updated_at - a.updated_at);
    const plan = folded[0].node;
    const matched = planLabel(plan).toLowerCase().includes(q) ? folded : folded.filter((run) => run.id.toLowerCase().includes(q));
    if (!matched.length) continue;
    const updated_at = folded[0].updated_at;
    const live = folded.some((run) => run.active);
    place(updated_at, updated_at, live, [{ kind: "plan", key, plan, runs: matched, total: folded.length, live, updated_at }]);
  }
  return Array.from(groups, ([label, blocks]) => ({
    label, rows: blocks.sort((a, b) => b.at - a.at).flatMap((block) => block.rows),
  })).filter(({ rows }) => rows.length > 0);
}

/** Runs carry no task text, so an unsaved run is named by what it is; its id stays in the tooltip. */
export function runTitle(run: ActivityRun) {
  if (run.kind === "delegate") return "Sub-agent";
  return run.node === undefined ? "Scheduled run" : `Scheduled run · step #${run.node}`;
}

function startOfDay(now: Date) {
  const day = new Date(now);
  day.setHours(0, 0, 0, 0);
  return day;
}

/** When a session last moved, as short as the sidebar's meta line allows: 00:53 today, a weekday this week, a date before. */
export function rowTime(ms: number, now = new Date()): string {
  const at = new Date(ms);
  const today = startOfDay(now);
  if (ms >= +today) return `${String(at.getHours()).padStart(2, "0")}:${String(at.getMinutes()).padStart(2, "0")}`;
  const week = new Date(today);
  week.setDate(week.getDate() - 6);
  if (ms >= +week) return at.toLocaleDateString("en", { weekday: "short" });
  return at.toLocaleDateString("en", { month: "short", day: "numeric" });
}

/** How long ago something happened: just now, 5m ago, 23h ago, 3d ago. */
export function relativeAge(ms: number, now = new Date()): string {
  const sec = Math.max(0, (+now - ms) / 1000);
  if (sec < 60) return "just now";
  if (sec < 3600) return `${Math.floor(sec / 60)}m ago`;
  if (sec < 86400) return `${Math.floor(sec / 3600)}h ago`;
  return `${Math.floor(sec / 86400)}d ago`;
}
