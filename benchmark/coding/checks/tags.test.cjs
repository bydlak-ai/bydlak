const { deepEqual, equal } = require("node:assert/strict");
const { test } = require("node:test");
const { tagCounts } = require("./build/counts.js");
const { normalizeTag } = require("./build/normalize.js");

test("canonicalizes with JavaScript trim and lowercase", () => {
  equal(normalizeTag("\u00a0MiXeD\n"), "mixed");
  equal(normalizeTag(" ÄΣ "), "äς");
  equal(normalizeTag("\t "), "");
});

test("counts duplicates, drops blanks, and does not mutate input", () => {
  const input = Object.freeze([" Z ", "x", " z", "\t", " X ", ""]);
  deepEqual(tagCounts(input), [["x", 2], ["z", 2]]);
  deepEqual(tagCounts([]), []);
  deepEqual(tagCounts([" ", "\u00a0"]), []);
});

test("sorts by code unit and treats object property names as ordinary keys", () => {
  deepEqual(tagCounts(["Ä", "Ｚ", "Z", "😀", "constructor", "__PROTO__", "__proto__"]), [
    ["__proto__", 2], ["constructor", 1], ["z", 1], ["ä", 1], ["😀", 1], ["ｚ", 1],
  ]);
});
