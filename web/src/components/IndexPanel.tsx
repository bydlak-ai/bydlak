import { useEffect, useRef, useState } from "react";
import { Copy, Loader2, RotateCcw, Search, Trash2, X } from "lucide-react";

import {
  ISSUE_URL, chipView, indexPercent, languageList, nextPollDelay, pollDelay, pollIndexStatus, purgeIndex, restartIndex, sameStatus, searchIndex,
  whyText,
  type IndexSearch, type IndexStatus,
} from "@/lib/codeintel";
import { useDocumentVisible } from "@/lib/useDocumentVisible";
import { relativeAge } from "@/lib/shellSessions";

/**
 * The index status, pulled (KTD20): every 2 s while it can change on its own
 * (starting, indexing, degraded), otherwise when the window regains focus.
 * Null while unknown or when the host has no engine (the routes 404); a
 * failed request keeps the last status and retries.
 */
export function useIndexStatus(): [IndexStatus | null, (s: IndexStatus) => void] {
  const [status, setStatus] = useState<IndexStatus | null>(null);
  const visible = useDocumentVisible();
  const delay = pollDelay(status);
  useEffect(() => {
    if (!visible) return;
    let alive = true;
    let timer: number | undefined;
    // Only the latest request may re-arm the timer: a focus while a fetch is
    // in flight starts another, and the stale one must not start a second
    // poll chain.
    let seq = 0;
    const load = () => {
      const id = ++seq;
      void pollIndexStatus().then((s) => {
        if (!alive || id !== seq) return;
        // Keep the previous object when nothing changed, so an idle poll
        // does not re-render the chip and the panel. A failed request keeps
        // the last status and is retried.
        if (s !== undefined) setStatus((prev) => (prev && s && sameStatus(prev, s) ? prev : s));
        const next = nextPollDelay(s);
        if (next !== null) timer = window.setTimeout(load, next);
      });
    };
    load();
    const onFocus = () => { window.clearTimeout(timer); load(); };
    window.addEventListener("focus", onFocus);
    return () => { alive = false; window.clearTimeout(timer); window.removeEventListener("focus", onFocus); };
    // Re-arm when polling turns on or off (e.g. after a restart from the panel).
  }, [visible, delay === null]);
  return [status, setStatus];
}

const TONE: Record<string, string> = {
  live: "text-accent",
  ok: "text-green",
  warn: "text-warn",
  bad: "text-red",
  quiet: "text-faint",
};

/** The footer chip: the index state at a glance; opens the panel. */
export function IndexChip({ status, open, onToggle }: { status: IndexStatus; open: boolean; onToggle: () => void }) {
  const chip = chipView(status);
  return (
    <button type="button" className={`shell-index cursor-pointer ${TONE[chip.tone]}`} data-state={status.state}
      aria-expanded={open} aria-controls="index-panel" title={chip.title} onClick={onToggle}>
      {chip.label}
    </button>
  );
}

function when(unixSeconds: number | undefined): string {
  return unixSeconds ? relativeAge(unixSeconds * 1000) : "not yet";
}

/** The index panel: state, progress, counts, languages, last refresh,
 *  skipped secrets, a search box with reasons, and restart and purge. */
export function IndexPanel({ status, onStatus, onClose, onOpenFile }: {
  status: IndexStatus;
  onStatus: (s: IndexStatus) => void;
  onClose: () => void;
  onOpenFile?: (path: string, line: number) => void;
}) {
  const [query, setQuery] = useState("");
  const [result, setResult] = useState<IndexSearch | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState<"" | "restart" | "purge">("");
  const [searching, setSearching] = useState(false);
  // Only the latest search may show its result: an earlier, slower one
  // must not replace it.
  const searchSeq = useRef(0);
  const input = useRef<HTMLInputElement>(null);
  const chip = chipView(status);
  const e = status.engine;
  const pct = indexPercent(status);

  useEffect(() => { input.current?.focus(); }, []);
  useEffect(() => {
    const onKey = (ev: KeyboardEvent) => { if (ev.key === "Escape") onClose(); };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  async function run<T>(kind: "restart" | "purge", work: () => Promise<T>, done: (v: T) => void) {
    setBusy(kind);
    setError("");
    try {
      done(await work());
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy("");
    }
  }

  const search = (ev: React.FormEvent) => {
    ev.preventDefault();
    const q = query.trim();
    if (!q) return;
    const id = ++searchSeq.current;
    setSearching(true);
    setError("");
    searchIndex(q).then(
      (r) => { if (id === searchSeq.current) setResult(r); },
      (err) => { if (id === searchSeq.current) setError(err instanceof Error ? err.message : String(err)); },
    ).finally(() => { if (id === searchSeq.current) setSearching(false); });
  };
  const canRun = status.state !== "off";

  const facts: [string, string][] = [
    ["State", status.reason ? `${status.state}: ${status.reason}` : status.state],
  ];
  if (status.state === "indexing") {
    facts.push(["Progress", pct !== undefined ? `${pct}%${e?.progress?.total ? ` (${e.progress.done} of ${e.progress.total} files)` : ""}` : "measuring…"]);
  }
  facts.push(["Files and chunks", `${e?.files ?? status.progress.files} files · ${e?.chunks ?? status.progress.chunks} chunks`]);
  if (e) {
    facts.push(["Languages", languageList(e.languages) || "none yet"]);
    facts.push(["Last refresh", when(e.last_refresh) + (e.stale ? " · re-check pending" : "")]);
    facts.push(["Skipped", `${e.skipped_secrets ?? 0} with secrets · ${e.skipped_files ?? 0} other`]);
  }
  if (status.root) facts.push(["Root", status.root]);
  if (status.crashes) facts.push(["Crashes", String(status.crashes)]);

  return (
    <section id="index-panel" role="dialog" aria-label="Code index" className="index-panel">
      <header className="flex items-center gap-2">
        <strong className="text-bright">Code index</strong>
        <span className={TONE[chip.tone]} data-state={status.state}>{chip.label}</span>
        <span className="flex-1" />
        <button type="button" className="index-panel-button" disabled={!canRun || busy !== ""}
          title="Restart the engine (clears its crash count)"
          onClick={() => void run("restart", restartIndex, onStatus)}>
          {busy === "restart" ? <Loader2 size={13} className="animate-spin" /> : <RotateCcw size={13} />} Restart
        </button>
        <button type="button" className="index-panel-button" disabled={!canRun || busy !== ""}
          title="Delete this workspace's index cache and rebuild it"
          onClick={() => { if (window.confirm("Delete the index cache for this workspace and rebuild it?")) void run("purge", purgeIndex, onStatus); }}>
          {busy === "purge" ? <Loader2 size={13} className="animate-spin" /> : <Trash2 size={13} />} Purge
        </button>
        <button type="button" className="index-panel-button" aria-label="Close" onClick={onClose}><X size={13} /></button>
      </header>
      {status.state === "indexing" && pct !== undefined && (
        <div className="index-progress" role="progressbar" aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100}>
          <span style={{ width: `${pct}%` }} />
        </div>
      )}
      <dl className="index-facts">
        {facts.map(([k, v]) => <div key={k}><dt>{k}</dt><dd title={v}>{v}</dd></div>)}
      </dl>
      {status.state === "failed" && status.report && <FailureReport report={status.report} />}
      <form className="index-search" onSubmit={search}>
        <Search size={13} aria-hidden="true" />
        <input ref={input} type="search" aria-label="Search the code index" placeholder={canRun ? "Search code (same ranking as the agent)" : "Indexing is off"}
          value={query} disabled={!canRun} onChange={(ev) => setQuery(ev.target.value)} />
        {searching && <Loader2 size={13} className="animate-spin" />}
      </form>
      {error && <p role="alert" className="text-red">{error}</p>}
      {result && <SearchResults result={result} onOpenFile={onOpenFile} />}
    </section>
  );
}

/** A failed index: asks the user to open an issue with the report. */
function FailureReport({ report }: { report: string }) {
  const [copied, setCopied] = useState(false);
  const copy = () => {
    void navigator.clipboard?.writeText(report).then(() => setCopied(true), () => setCopied(false));
  };
  return (
    <div className="index-failure" role="alert">
      <p>
        Please <a href={ISSUE_URL} target="_blank" rel="noreferrer">open an issue</a> and paste the report below.
        Paths and names are removed from it; check it before sending.
      </p>
      <pre className="index-report">{report}</pre>
      <button type="button" className="index-panel-button" onClick={copy}>
        <Copy size={13} /> {copied ? "Copied" : "Copy report"}
      </button>
    </div>
  );
}

function SearchResults({ result, onOpenFile }: { result: IndexSearch; onOpenFile?: (path: string, line: number) => void }) {
  if (result.hits.length === 0) {
    return <p className="index-empty" role="status">{result.abstained ? "No confident match." : "No hits."} {result.text.split("\n").slice(1, 3).join(" ")}</p>;
  }
  return (
    <ol className="index-hits" aria-label="Search results">
      {result.hits.map((hit, i) => (
        <li key={`${hit.path}:${hit.start}`}>
          <div className="flex min-w-0 items-baseline gap-2">
            <span className="text-faint">{i + 1}.</span>
            {onOpenFile ? (
              <button type="button" className="index-hit-path" title={`Open ${hit.path}`} onClick={() => onOpenFile(hit.path, hit.start)}>
                {hit.path}:{hit.start}-{hit.end}
              </button>
            ) : <span className="index-hit-path">{hit.path}:{hit.start}-{hit.end}</span>}
            {hit.label && <span className="truncate text-muted">{hit.label}</span>}
          </div>
          <div className="index-why">{whyText(hit)}</div>
          {hit.snippet && <pre className="index-snippet">{hit.snippet}</pre>}
        </li>
      ))}
      {(result.excluded ?? 0) > 0 && <li className="text-faint">{result.excluded} hit(s) hidden by agent-ignore files</li>}
    </ol>
  );
}
