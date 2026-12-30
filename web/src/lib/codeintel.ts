/**
 * Code intelligence in the UI (KTD20): the index status the chip and panel
 * poll, the panel's search, and the transcript's reading of search_code
 * results and automatic-help attachments. Pure helpers plus fetchers — no
 * React — so the node tests import it as is.
 */

import { errorText } from "./api.ts";

export type IndexPhase = "off" | "starting" | "indexing" | "ready" | "degraded" | "failed";

/** The engine's own bydlak/status answer, present while it runs. */
export interface EngineStatus {
  state: string;
  files: number;
  chunks: number;
  progress?: { done: number; total: number };
  /** Indexed share of the workspace, percent. */
  coverage?: number;
  skipped_files?: number;
  skipped_secrets?: number;
  languages?: Record<string, number>;
  /** Unix seconds of the last completed walk; 0 for none. */
  last_refresh?: number;
  stale?: boolean;
  cache?: string;
  lexical?: string;
  embedded?: number;
}

/** GET /api/index. */
export interface IndexStatus {
  state: IndexPhase;
  reason?: string;
  root?: string;
  progress: { files: number; chunks: number };
  engine_version?: string;
  crashes?: number;
  since?: string;
  /** The folder the per-folder switch is keyed by, and its settings key. */
  folder?: string;
  folder_key?: string;
  /** The folder is a git work tree, where indexing defaults to on. */
  folder_git?: boolean;
  engine?: EngineStatus;
  /** Set when the index failed: a bug report with paths and names removed. */
  report?: string;
}

/** Where users report a failed code index. */
export const ISSUE_URL = "https://github.com/bydlak-ai/bydlak/issues/new";

/** One hit: what the agent saw plus the engine's "why this hit" numbers. */
export interface IndexHit {
  path: string;
  start: number;
  end: number;
  reason: string;
  label?: string;
  snippet: string;
  why?: Record<string, unknown>;
}

/** GET /api/index/search. */
export interface IndexSearch {
  query: string;
  state: IndexPhase;
  coverage?: number;
  abstained?: boolean;
  excluded?: number;
  hits: IndexHit[];
  text: string;
}

async function failure(res: Response, what: string): Promise<Error> {
  return new Error(await errorText(res, `${what}: ${res.status}`));
}

/** One status request: the status, null when the host has no engine (the
 *  route 404s), or undefined when the request failed and is worth retrying. */
export async function pollIndexStatus(get: typeof fetch = fetch): Promise<IndexStatus | null | undefined> {
  try {
    const res = await get("/api/index");
    if (res.ok) return (await res.json()) as IndexStatus;
    return res.status === 404 ? null : undefined;
  } catch {
    return undefined;
  }
}

/** Null when the host has no engine (the routes 404) or cannot be reached. */
export async function fetchIndexStatus(): Promise<IndexStatus | null> {
  return (await pollIndexStatus()) ?? null;
}

export async function searchIndex(query: string): Promise<IndexSearch> {
  const res = await fetch(`/api/index/search?${new URLSearchParams({ q: query })}`);
  if (!res.ok) throw await failure(res, "search");
  return (await res.json()) as IndexSearch;
}

export async function restartIndex(): Promise<IndexStatus> {
  const res = await fetch("/api/index/restart", { method: "POST" });
  if (!res.ok) throw await failure(res, "restart");
  return (await res.json()) as IndexStatus;
}

export async function purgeIndex(): Promise<IndexStatus> {
  const res = await fetch("/api/index/purge", { method: "POST" });
  if (!res.ok) throw await failure(res, "purge");
  return (await res.json()) as IndexStatus;
}

/** The indexed share in whole percent while indexing, or undefined. */
export function indexPercent(s: IndexStatus): number | undefined {
  const e = s.engine;
  if (!e) return undefined;
  if (typeof e.coverage === "number" && e.coverage > 0) return Math.min(100, Math.floor(e.coverage));
  const p = e.progress;
  if (p && p.total > 0) return Math.min(100, Math.floor((p.done / p.total) * 100));
  return undefined;
}

export type ChipTone = "live" | "ok" | "warn" | "bad" | "quiet";

/** The status chip: a short label and a tone for each state. */
export function chipView(s: IndexStatus): { label: string; tone: ChipTone; title: string } {
  const why = s.reason ? `: ${s.reason}` : "";
  switch (s.state) {
    case "indexing": {
      const pct = indexPercent(s);
      return { label: pct === undefined ? "indexing" : `indexing ${pct}%`, tone: "live",
        title: `Code index: indexing, ${s.progress.files} files so far` };
    }
    case "ready":
      return { label: "index ready", tone: "ok", title: `Code index: ready, ${s.progress.files} files, ${s.progress.chunks} chunks` };
    case "starting":
      return { label: "index starting", tone: "live", title: "Code index: starting the engine" };
    case "degraded":
      return { label: "index degraded", tone: "warn", title: `Code index: degraded${why}` };
    case "failed":
      return { label: "index failed", tone: "bad", title: `Code index: failed${why}` };
    case "off":
    default:
      return { label: "index off", tone: "quiet", title: `Code index: off${why}` };
  }
}

/** Poll every 2 s while the state can change on its own, else only on focus. */
export function pollDelay(s: IndexStatus | null): number | null {
  if (!s) return null;
  return s.state === "indexing" || s.state === "starting" || s.state === "degraded" ? 2000 : null;
}

/** How long to wait after a failed status request before trying again. */
export const RETRY_DELAY = 5000;

/** The delay before the next poll after one returned s (see pollIndexStatus):
 *  a failed request is retried, keeping the last status shown meanwhile. */
export function nextPollDelay(s: IndexStatus | null | undefined): number | null {
  return s === undefined ? RETRY_DELAY : pollDelay(s);
}

/** Whether two status polls carry the same fields (the host serializes them
 *  in a fixed order). */
export function sameStatus(a: IndexStatus, b: IndexStatus): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}

/** Languages, most files first: "go 120 · rust 40". */
export function languageList(langs: Record<string, number> | undefined, max = 6): string {
  if (!langs) return "";
  return Object.entries(langs)
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .slice(0, max)
    .map(([name, n]) => `${name} ${n}`)
    .join(" · ");
}

function num(v: unknown): number | undefined {
  return typeof v === "number" && Number.isFinite(v) ? v : undefined;
}

/**
 * Why a hit was returned, in words: its reason tag and the signals that
 * placed it — rank and score of each retriever, and the boosts applied.
 */
export function whyText(hit: { reason: string; why?: Record<string, unknown> }): string {
  const w = hit.why ?? {};
  const parts = [hit.reason];
  const dr = num(w.dense_rank), d = num(w.dense);
  if (dr !== undefined || d !== undefined) {
    parts.push(`semantic${dr !== undefined ? ` #${dr + 1}` : ""}${d !== undefined ? ` (${d.toFixed(2)})` : ""}`);
  }
  const lr = num(w.lexical_rank), l = num(w.lexical);
  if (lr !== undefined || l !== undefined) {
    parts.push(`keywords${lr !== undefined ? ` #${lr + 1}` : ""}${l !== undefined ? ` (${l.toFixed(2)})` : ""}`);
  }
  for (const [key, label] of [["definition_boost", "definition"], ["path_boost", "path"], ["file_boost", "file"]] as const) {
    const b = num(w[key]);
    // Boosts are added to the fused score; zero means none applied.
    if (b !== undefined && Math.abs(b) >= 0.0005) parts.push(`${label} +${b.toFixed(3)}`);
  }
  // The penalty multiplies the score; 1 means none.
  const p = num(w.penalty);
  if (p !== undefined && p !== 0 && p !== 1) parts.push(`penalty ×${p.toFixed(2)}`);
  const score = num(w.score);
  if (score !== undefined) parts.push(`score ${score.toFixed(3)}`);
  return parts.join(" · ");
}

/** The marker automatic help puts in a grep or find result's Details. */
export const ASSIST_KEY = "codeintel_assist";
const ASSIST_HEAD = "\n\n[automatic help:";

export interface AssistAttachment {
  tool: string;
  query: string;
  hits: string[];
  tokens: number;
  /** The attachment's text as the agent saw it (header line and fenced hits). */
  text: string;
  /** Its hits parsed back out of the text. */
  parsed: IndexHit[];
}

function record(v: unknown): Record<string, unknown> | undefined {
  return v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : undefined;
}

/**
 * Splits a grep or find result into the tool's own output and the
 * automatic-help attachment that rides on it (R23). Only a result whose
 * Details carry the marker has one, so grep output that merely contains the
 * header text is never mistaken for help.
 */
export function splitAssist(result: { Content: string; Details?: unknown }): { own: string; assist?: AssistAttachment } {
  const marker = record(record(result.Details)?.[ASSIST_KEY]);
  if (!marker) return { own: result.Content };
  const at = result.Content.lastIndexOf(ASSIST_HEAD);
  const own = at >= 0 ? result.Content.slice(0, at) : result.Content;
  const text = at >= 0 ? result.Content.slice(at + 2) : "";
  return {
    own,
    assist: {
      tool: typeof marker.tool === "string" ? marker.tool : "",
      query: typeof marker.query === "string" ? marker.query : "",
      hits: Array.isArray(marker.hits) ? marker.hits.filter((h): h is string => typeof h === "string") : [],
      tokens: num(marker.tokens) ?? 0,
      text,
      parsed: parseHits(text),
    },
  };
}

const TITLE = /^(\d+)\. (.+?):(\d+)-(\d+) \((symbol|path|lexical|semantic)\)(?: (.*))?$/;

/** Reads the numbered hits out of a search_code text (inside its fence). */
export function parseHits(text: string): IndexHit[] {
  const lines = text.split("\n");
  const open = lines.findIndex((l) => l.startsWith("<repository-data"));
  const close = lines.lastIndexOf("</repository-data>");
  if (open < 0 || close <= open) return [];
  const hits: IndexHit[] = [];
  const bodies: string[][] = [];
  for (let i = open + 1; i < close; i++) {
    const m = TITLE.exec(lines[i]);
    if (m && Number(m[1]) === hits.length + 1 && (i === open + 1 || lines[i - 1] === "")) {
      hits.push({ path: m[2], start: Number(m[3]), end: Number(m[4]), reason: m[5], label: m[6] || undefined, snippet: "" });
      bodies.push([]);
    } else if (hits.length) {
      bodies[bodies.length - 1].push(lines[i]);
    }
  }
  hits.forEach((h, i) => {
    const b = bodies[i];
    while (b.length && b[b.length - 1] === "") b.pop();
    h.snippet = b.join("\n");
  });
  return hits;
}

/**
 * search_code's result for the transcript: the hits in rank order, each with
 * the breakdown from Details (`bydlak/search`, which the model never sees),
 * plus the header line (state, coverage) and whether it abstained.
 */
export function searchCallView(result: { Content: string; Details?: unknown }): {
  header: string;
  hits: IndexHit[];
  abstained: boolean;
  excluded: number;
  note: string;
} {
  const meta = record(record(result.Details)?.["bydlak/search"]);
  const why = Array.isArray(meta?.hits) ? (meta.hits as unknown[]).map(record) : [];
  const hits = parseHits(result.Content).map((h, i, all) => {
    const w = why.length === all.length ? why[i]
      : why.find((x) => x && num(x.start_line) === h.start && num(x.end_line) === h.end && x.reason === h.reason);
    return w ? { ...h, why: w } : h;
  });
  const lines = result.Content.split("\n");
  const header = lines[0]?.startsWith("[index") ? lines[0] : "";
  const fence = lines.findIndex((l) => l.startsWith("<repository-data"));
  const note = hits.length ? "" : lines.slice(header ? 1 : 0, fence >= 0 ? fence : undefined).join(" ").trim();
  return { header, hits, abstained: meta?.abstained === true, excluded: num(meta?.excluded) ?? 0, note };
}

/** outline and find_symbol results: their non-empty lines. */
export function symbolLines(content: string): string[] {
  return content.split("\n").filter((l) => l.trim() !== "");
}

/** The code_intel block of the host settings. */
export interface CodeIntelSettings {
  enabled?: boolean;
  all_folders?: boolean;
  auto_assist?: boolean;
  folders?: Record<string, boolean>;
}

/** The patch that sets (or, with null, clears) one folder's switch. The
 *  whole map travels, so clearing the last switch is still a change. */
export function withFolderSwitch(c: CodeIntelSettings | undefined, key: string, on: boolean | null): CodeIntelSettings {
  const folders = { ...(c?.folders ?? {}) };
  if (on === null) delete folders[key];
  else folders[key] = on;
  return { folders };
}

/** Whether indexing is on for a folder (IndexRoot's rules): never with the
 *  global switch off; else the folder's own switch; else on in a git work
 *  tree and, elsewhere, only with all_folders. */
export function folderIndexing(c: CodeIntelSettings | undefined, key: string | undefined, git: boolean): boolean {
  if (c?.enabled === false) return false;
  if (key && c?.folders && key in c.folders) return c.folders[key];
  return git || c?.all_folders === true;
}
