import { useEffect, useId, useRef, useState } from "react";
import { RefreshCw } from "lucide-react";
import { fetchCheckEvidence, type CheckEvidence } from "@/lib/checkEvidence";
import { useDocumentVisible } from "@/lib/useDocumentVisible";
import "./check-evidence.css";

const CHECK_STATUSES = new Set(["passed", "failed", "blocked", "not checked"]);
const EVIDENCE_POLL_MS = 5000;

type Evidence = CheckEvidence | "unavailable" | null;

/** The current worktree check, polled while the view is active and visible,
 *  and read again whenever a turn starts or ends. */
function useCheckEvidence(active: boolean, running: boolean): { evidence: Evidence; refresh: () => void } {
  const visible = useDocumentVisible();
  const [evidence, setEvidence] = useState<Evidence>(null);
  const [refresh, setRefresh] = useState(0);

  useEffect(() => {
    setEvidence(null);
    if (!active || !visible) return;
    const controller = new AbortController();
    const { signal } = controller;
    let timer: number;
    const load = async () => {
      try {
        const result = await fetchCheckEvidence(signal);
        if (!signal.aborted) setEvidence(CHECK_STATUSES.has(result?.status) ? result : "unavailable");
      } catch {
        if (!signal.aborted) setEvidence("unavailable");
      } finally {
        if (!signal.aborted) timer = window.setTimeout(load, EVIDENCE_POLL_MS);
      }
    };
    void load();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [active, visible, running, refresh]);

  return { evidence, refresh: () => setRefresh(n => n + 1) };
}

function EvidenceDetails({ evidence }: { evidence: Evidence }) {
  const result = evidence === "unavailable" ? null : evidence;
  return (
    <>
      <p>Read-only snapshot of this checkout. It is not a verdict on this run or task.</p>
      {evidence === "unavailable" && <p>Could not read worktree evidence.</p>}
      {result?.tree && <p>Tree: <code>{result.tree}</code></p>}
      {!!result?.command?.length && <p>Command: <code>{JSON.stringify(result.command)}</code></p>}
      {result?.reason && <p className="check-evidence-reason">{result.reason}</p>}
    </>
  );
}

function evidenceStatus(evidence: Evidence): string {
  return evidence === "unavailable" ? evidence : evidence?.status ?? "reading…";
}

export function CheckEvidencePanel({ active, running }: { active: boolean; running: boolean }) {
  const { evidence, refresh } = useCheckEvidence(active, running);
  const status = evidenceStatus(evidence);

  return (
    <section className="check-evidence" aria-label="Worktree evidence">
      <details>
        <summary>
          <span>Current worktree check</span>{" "}
          <span className="check-evidence-status" data-status={status} role="status">{status}</span>
        </summary>
        <div className="check-evidence-details">
          <EvidenceDetails evidence={evidence} />
        </div>
      </details>
      <button
        type="button"
        aria-label="Refresh worktree evidence"
        title="Refresh worktree evidence (does not run checks)"
        onClick={refresh}
      >
        <RefreshCw size={14} aria-hidden="true" />
      </button>
    </section>
  );
}

const PILL_GLYPH: Record<string, string> = { passed: "✓", failed: "✕", blocked: "–" };
const PILL_LABEL: Record<string, string> = {
  passed: "Worktree passed",
  failed: "Worktree failed",
  blocked: "Worktree blocked",
  "not checked": "Worktree not checked",
  unavailable: "Worktree check unavailable",
};

/**
 * The same worktree check as a small dashed pill for the chat header: status
 * glyph and word, a refresh button, and the snapshot's details in a popover.
 */
export function CheckEvidencePill({ active, running }: { active: boolean; running: boolean }) {
  const { evidence, refresh } = useCheckEvidence(active, running);
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const popover = useId();
  const status = evidenceStatus(evidence);

  useEffect(() => {
    if (!open) return;
    const away = (event: PointerEvent) => {
      if (!root.current?.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", away);
    return () => document.removeEventListener("pointerdown", away);
  }, [open]);

  return (
    <div
      ref={root}
      className="check-pill"
      data-status={status}
      onKeyDown={(event) => {
        if (event.key === "Escape" && open) {
          event.stopPropagation();
          setOpen(false);
        }
      }}
    >
      <button
        type="button"
        className="check-pill-label"
        aria-expanded={open}
        aria-controls={open ? popover : undefined}
        title="Current worktree check"
        onClick={() => setOpen(!open)}
      >
        <span className="check-pill-glyph" aria-hidden="true">{PILL_GLYPH[status] ?? "○"}</span>
        <span role="status">{PILL_LABEL[status] ?? "Reading worktree…"}</span>
      </button>
      <button
        type="button"
        className="check-pill-refresh"
        aria-label="Refresh worktree evidence"
        title="Refresh worktree evidence (does not run checks)"
        onClick={refresh}
      >
        <RefreshCw size={13} aria-hidden="true" />
      </button>
      {open && (
        <div id={popover} className="check-pill-popover" role="region" aria-label="Worktree evidence">
          <EvidenceDetails evidence={evidence} />
        </div>
      )}
    </div>
  );
}
