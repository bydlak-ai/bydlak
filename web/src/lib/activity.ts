/**
 * One shared /api/activity poller for the whole window. Every consumer
 * (the activity tab, each run tab's status check) used to run its own
 * identical 5s interval — N tabs = N+1 polls — and kept polling with the
 * window hidden. One subscription fans the same response out to everyone,
 * and the interval pauses entirely while the document is hidden (resuming
 * with an immediate tick on visibility).
 */
import { useEffect, useState } from "react";

import { fetchActivity, type Activity, type ActivityRun, type PlanNode } from "./api.ts";

const POLL_MS = 5000;

type Sub = (a: Activity) => void;
export type ActivityFeed =
  | { status: "loading" | "unavailable" }
  | { status: "ready"; activity: Activity };
const subs = new Set<(feed: ActivityFeed) => void>();
let timer: number | undefined;
let inflight = false;
let last: ActivityFeed = { status: "loading" };
let listening = false;

async function tick() {
  if (inflight) return;
  inflight = true;
  try {
    const activity = await fetchActivity();
    if (!Array.isArray(activity?.standing) || !Array.isArray(activity?.runs) ||
        activity.runs.some(run => !run || typeof run.id !== "string" ||
          typeof run.chat !== "string" || typeof run.active !== "boolean" ||
          !Number.isFinite(run.updated_at) || !["delegate", "scheduled"].includes(run.kind)) ||
        activity.standing.some(task => !task || !Number.isSafeInteger(task.node) ||
          typeof task.goal !== "string" || typeof task.status !== "string")) {
      throw new Error("Invalid activity response");
    }
    last = { status: "ready", activity };
  } catch {
    last = { status: "unavailable" };
  } finally {
    inflight = false;
  }
  for (const sub of subs) sub(last);
}

function running(): boolean {
  return timer !== undefined;
}

function start() {
  if (running() || subs.size === 0 || document.visibilityState !== "visible") return;
  void tick();
  timer = window.setInterval(() => void tick(), POLL_MS);
}

function stop() {
  if (timer !== undefined) {
    window.clearInterval(timer);
    timer = undefined;
  }
}

function onVisibility() {
  if (document.visibilityState === "visible") start();
  else stop();
}

export function subscribeActivity(fn: Sub): () => void {
  return subscribeActivityFeed(feed => {
    if (feed.status === "ready") fn(feed.activity);
  });
}

export function subscribeActivityFeed(fn: (feed: ActivityFeed) => void): () => void {
  subs.add(fn);
  fn(last);
  if (!listening) {
    listening = true;
    document.addEventListener("visibilitychange", onVisibility);
  }
  start();
  return () => {
    subs.delete(fn);
    if (subs.size === 0) {
      stop();
      last = { status: "loading" };
    }
  };
}

export function useActivityFeed(): ActivityFeed {
  const [feed, setFeed] = useState(last);
  useEffect(() => subscribeActivityFeed(setFeed), []);
  return feed;
}

export function useActivity(): Activity | null {
  const feed = useActivityFeed();
  return feed.status === "ready" ? feed.activity : null;
}

export function isRunning(run: ActivityRun): boolean {
  return run.active && !run.stale;
}

export function groupActivityRuns(runs: ActivityRun[]): ActivityRun[][] {
  const groups = new Map<string, ActivityRun[]>();
  for (const run of runs) {
    const key = JSON.stringify([run.chat, run.kind, run.node]);
    const group = groups.get(key);
    if (group) group.push(run);
    else groups.set(key, [run]);
  }
  return [...groups.values()];
}

export function runAttempt(run: ActivityRun, node?: PlanNode) {
  if (!node || node.node !== run.node) return undefined;
  return node.attempts?.reduce<NonNullable<PlanNode["attempts"]>[number] | undefined>(
    (latest, attempt) => attempt.session === run.id && (!latest || attempt.at >= latest.at) ? attempt : latest,
    undefined,
  );
}

export function conditionHeld(outcome?: string): boolean {
  return outcome === "condition held" || outcome?.startsWith("condition held: ") === true;
}

export function runState(run: ActivityRun, node?: PlanNode): string {
  if (isRunning(run)) return "Running";
  if (run.stale) return "Stale";
  const attempt = runAttempt(run, node);
  if (conditionHeld(attempt?.outcome)) return "Condition held";
  if (attempt?.verdict === "fail") return "Failed";
  if (attempt?.verdict === "inconclusive") return "Inconclusive";
  if (attempt?.verdict === "success") return "Success recorded";
  return "Idle";
}
