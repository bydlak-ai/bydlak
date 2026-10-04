import assert from "node:assert/strict";
import { test } from "node:test";
import { recentChatSessions } from "../src/lib/chatSessions.ts";

const session = (id, updated_at) => ({ id, title: `Title ${id}`, updated_at });

test("resume cards show the three latest other persisted sessions without rewriting their titles", () => {
  const sessions = [session("old", 1), session("third", 2), session("first", 5), session("draft", 6), session("second", 4)];
  assert.deepEqual(recentChatSessions(sessions, "draft"), [sessions[2], sessions[4], sessions[1]]);
  assert.equal(sessions[0].id, "old");
});

test("empty history stays empty and fewer than three sessions are not padded", () => {
  assert.deepEqual(recentChatSessions([], null), []);
  const only = session("only", 1);
  assert.deepEqual(recentChatSessions([only], null), [only]);
});
