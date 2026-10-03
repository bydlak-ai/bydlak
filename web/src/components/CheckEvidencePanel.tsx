import { useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import { fetchCheckEvidence, type CheckEvidence } from "@/lib/checkEvidence";
import { useDocumentVisible } from "@/lib/useDocumentVisible";
import "./check-evidence.css";

const CHECK_STATUSES = new Set(["passed", "failed", "blocked", "not checked"]);
const EVIDENCE_POLL_MS = 5000;

export function CheckEvidencePanel({ active, running }: { active: boolean; running: boolean }) {
  const visible = useDocumentVisible();
  const [evidence, setEvidence] = useState<CheckEvidence | "unavailable" | null>(null);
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

  const result = evidence === "unavailable" ? null : evidence;
  const status = evidence === "unavailable" ? evidence : result?.status ?? "reading…";

  return (
    <section className="check-evidence" aria-label="Worktree evidence">
      <details>
        <summary>
          <span>Current worktree check</span>{" "}
          <span className="check-evidence-status" data-status={status} role="status">{status}</span>
        </summary>
        <div className="check-evidence-details">
          <p>Read-only snapshot of this checkout. It is not a verdict on this run or task.</p>
          {evidence === "unavailable" && <p>Could not read worktree evidence.</p>}
          {result?.tree && <p>Tree: <code>{result.tree}</code></p>}
          {!!result?.command?.length && <p>Command: <code>{JSON.stringify(result.command)}</code></p>}
          {result?.reason && <p className="check-evidence-reason">{result.reason}</p>}
        </div>
      </details>
      <button
        type="button"
        aria-label="Refresh worktree evidence"
        title="Refresh worktree evidence (does not run checks)"
        onClick={() => setRefresh(n => n + 1)}
      >
        <RefreshCw size={14} aria-hidden="true" />
      </button>
    </section>
  );
}
