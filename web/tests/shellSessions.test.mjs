import assert from "node:assert/strict";
import test from "node:test";
import { groupSessions, relativeAge, rowTime } from "../src/lib/shellSessions.ts";

const now = new Date(2026, 11, 6, 15);
const session = (id, updated_at, title = id) => ({ id, title, updated_at });
const owner = (id, chat, active) => ({ id, chat, active, kind: "delegate", updated_at: 0 });

test("groups real sessions by last update and keeps active children under their owners", () => {
  const groups = groupSessions([
    session("old", +now - 10 * 86400000), session("today", +now - 1000),
    session("week", +now - 3 * 86400000), session("root", 1), session("child", 2),
    session("orphan", 3),
  ], [owner("child", "root", true), owner("orphan", "missing", false)], new Set(), "", now);
  assert.deepEqual(groups.map(({ label, rows }) => [label, rows.map(({ session, depth, live }) => [session.id, depth, live])]), [
    ["Live", [["root", 0, false], ["child", 1, true]]],
    ["Today", [["today", 0, false]]], ["This week", [["week", 0, false]]],
    ["Older", [["old", 0, false], ["orphan", 0, false]]]
  ]);
});

test("search is case-insensitive, matches IDs, and retains matching children with their owner", () => {
  const groups = groupSessions([session("s-123", 1, "A title"), session("root", 2), session("other", 3)],
    [owner("s-123", "root", false)], new Set(["s-123"]), " S-123 ", now);
  assert.deepEqual(groups.map(({ label, rows }) => [label, rows.map(({ session }) => session.id)]), [["Live", ["root", "s-123"]]]);
});

test("includes owned runs omitted by the history endpoint regardless of activity order", () => {
  const groups = groupSessions([session("root", +now)], [
    owner("grandchild", "child", true), owner("child", "root", false),
  ], new Set(), "", now);
  assert.deepEqual(groups[0].rows.map(({ session, depth }) => [session.id, depth]), [
    ["root", 0], ["child", 1], ["grandchild", 2],
  ]);
});

test("counts each session's nested sub-agents and live ones, and lists their ancestors", () => {
  const groups = groupSessions([session("root", +now)], [
    owner("grandchild", "child", true), owner("child", "root", false), owner("sibling", "root", false),
  ], new Set(), "", now);
  assert.deepEqual(groups[0].rows.map(({ session, ancestors, herd, liveHerd }) => [session.id, ancestors, herd, liveHerd]), [
    ["root", [], 3, 1], ["child", ["root"], 1, 1], ["grandchild", ["root", "child"], 0, 0], ["sibling", ["root"], 0, 0],
  ]);
});

test("formats the row time as a clock today, a weekday this week, and a date before", () => {
  assert.equal(rowTime(new Date(2026, 11, 6, 0, 53).getTime(), now), "00:53");
  assert.equal(rowTime(new Date(2026, 11, 3, 9).getTime(), now), "Thu");
  assert.equal(rowTime(new Date(2026, 10, 20, 9).getTime(), now), "Nov 20");
});

test("formats ages in the largest whole unit", () => {
  assert.equal(relativeAge(+now - 20000, now), "just now");
  assert.equal(relativeAge(+now - 5 * 60000, now), "5m ago");
  assert.equal(relativeAge(+now - 23.5 * 3600000, now), "23h ago");
  assert.equal(relativeAge(+now - 3 * 86400000, now), "3d ago");
});

test("names runs without a saved session by kind and keeps the run for its id and time", () => {
  const groups = groupSessions([session("root", +now)], [owner("sess-1796", "root", false)], new Set(), "", now);
  const [root, child] = groups[0].rows;
  assert.equal(child.session.title, "Sub-agent");
  assert.equal(child.run.id, "sess-1796");
  assert.equal(root.run, undefined);
});

const scheduled = (id, chat, node, updated_at, extra = {}) => ({ id, chat, node, kind: "scheduled", active: false, updated_at, ...extra });

test("folds scheduled runs whose chat is gone into one row per plan, placed by their newest run", () => {
  const groups = groupSessions([session("today", +now - 1000), session("older", +now - 30 * 86400000)], [
    ...Array.from({ length: 7 }, (_, i) => scheduled(`r${i}`, "gone", 205, +now - 3 * 86400000 - i, { stale: true })),
    scheduled("s1", "gone", 206, +now - 5000, { active: true }),
    scheduled("kept", "today", 207, +now - 2000),
  ], new Set(), "", now);
  const shape = (row) => row.kind === "plan" ? [row.key, row.total, row.runs.length, row.live] : [row.session.id, row.depth];
  assert.deepEqual(groups.map(({ label, rows }) => [label, rows.map(shape)]), [
    ["Live", [["plan:206", 1, 1, true]]],
    ["Today", [["today", 0], ["kept", 1]]],
    ["This week", [["plan:205", 7, 7, false]]],
    ["Older", [["older", 0]]],
  ]);
  assert.deepEqual(groups[2].rows[0].runs.map((run) => run.id), ["r0", "r1", "r2", "r3", "r4", "r5", "r6"]);
});

test("a filter keeps a plan row for its label or for the runs it matches", () => {
  const runs = [scheduled("sess-a", "gone", 205, 2), scheduled("sess-b", "gone", 205, 1)];
  const rowsFor = (query) => groupSessions([], runs, new Set(), query, now).flatMap(({ rows }) => rows);
  assert.deepEqual(rowsFor("step #205").map((row) => [row.total, row.runs.length]), [[2, 2]]);
  assert.deepEqual(rowsFor("SESS-B").map((row) => [row.total, row.runs.map((run) => run.id)]), [[2, ["sess-b"]]]);
  assert.deepEqual(rowsFor("nothing"), []);
});
