export type DiffLine = { kind: "add" | "del" | "ctx" | "gap"; text: string };

function parseDiff(diff: string): DiffLine[] {
  return diff.split("\n").map((line): DiffLine => {
    if (line.trim() === "...") return { kind: "gap", text: "" };
    const m = line.match(/^([+\- ])\s*\d+(?: (.*))?$/);
    if (!m) return { kind: "ctx", text: line };
    const kind = m[1] === "+" ? "add" : m[1] === "-" ? "del" : "ctx";
    return { kind, text: m[2] ?? "" };
  });
}

export function settledDiffLines(tool: string, details: unknown, content: string): DiffLine[] {
  const d = typeof details === "object" && details !== null
    ? (details as { diff?: unknown; overwrite?: unknown })
    : {};
  if (typeof d.diff === "string" && d.diff) return parseDiff(d.diff);
  if (tool !== "write") return [];
  if (d.overwrite === true) return [{ kind: "ctx", text: "(no content change)" }];
  if (d.overwrite !== false) return [{ kind: "ctx", text: "(before/after evidence unavailable)" }];
  return additionLines(content);
}

export function additionLines(content: string): DiffLine[] {
  return content ? content.replace(/\n$/, "").split("\n").map((text) => ({ kind: "add", text })) : [];
}
