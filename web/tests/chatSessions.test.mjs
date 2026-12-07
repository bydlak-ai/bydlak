import assert from "node:assert/strict";
import { test } from "node:test";
import { planProgress, resumePicks, whenLabel } from "../src/lib/chatSessions.ts";

const session = (id, updated_at) => ({ id, title: `Title ${id}`, updated_at });
const run = (chat, kind, updated_at, node) => ({ id: `run-${chat}-${updated_at}`, chat, kind, active: false, updated_at, node });

test("resume picks the latest other session, without rewriting titles or the list", () => {
  const sessions = [session("old", 1), session("first", 5), session("draft", 6), session("second", 4)];
  const picks = resumePicks(sessions, [], "draft");
  assert.equal(picks.latest, sessions[1]);
  assert.equal(picks.busiest, undefined);
  assert.equal(picks.planNode, undefined);
  assert.deepEqual(sessions.map((s) => s.id), ["old", "first", "draft", "second"]);
});

test("empty history picks nothing", () => {
  assert.deepEqual(resumePicks([], [], null), { latest: undefined, busiest: undefined, planNode: undefined });
});

test("the busiest session counts delegate runs only and is never the latest card again", () => {
  const sessions = [session("latest", 9), session("parent", 5), session("quiet", 4), session("tie", 3)];
  const runs = [
    run("latest", "delegate", 9), run("latest", "delegate", 9), run("latest", "delegate", 9),
    run("parent", "delegate", 5), run("parent", "delegate", 5),
    run("tie", "delegate", 3), run("tie", "delegate", 3),
    run("quiet", "scheduled", 8, 205), run("quiet", "scheduled", 7, 205), run("quiet", "scheduled", 6, 205),
    run("gone", "delegate", 2),
  ];
  const picks = resumePicks(sessions, runs, null);
  assert.equal(picks.latest.id, "latest");
  assert.deepEqual(picks.busiest, { session: sessions[1], subAgents: 2 });
});

test("the plan comes from the most recent run that has a node", () => {
  const runs = [run("a", "scheduled", 5, 205), run("a", "delegate", 9), run("b", "scheduled", 7, 230)];
  assert.equal(resumePicks([], runs, null).planNode, 230);
});

test("plan progress counts done steps and names the first failed one by order", () => {
  const node = (n, seq, status) => ({ node: n, seq, status, goal: `goal ${n}`, executor: "agent" });
  const plan = { plan: 205, title: "Roadmap", nodes: [node(3, 3, "failed"), node(1, 1, "done"), node(2, 2, "failed"), node(4, 4, "pending")] };
  const progress = planProgress(plan);
  assert.equal(progress.done, 1);
  assert.equal(progress.total, 4);
  assert.deepEqual(progress.failed.map((n) => n.node), [2, 3]);
  assert.equal(progress.next.node, 4);
});

test("card times read as today, this week, or a date", () => {
  const now = new Date(2026, 11, 7, 12, 0);
  assert.match(whenLabel(new Date(2026, 11, 7, 0, 53).getTime(), now), /^Today · /);
  assert.equal(whenLabel(new Date(2026, 11, 4, 9, 0).getTime(), now), "This week");
  assert.doesNotMatch(whenLabel(new Date(2026, 10, 1).getTime(), now), /Today|This week/);
  assert.equal(whenLabel(0, now), undefined);
});
