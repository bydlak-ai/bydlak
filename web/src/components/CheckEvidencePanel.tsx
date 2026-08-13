import { useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import { fetchCheckEvidence, type CheckEvidence } from "@/lib/checkEvidence";
import { useDocumentVisible } from "@/lib/useDocumentVisible";

const statusColor: Record<CheckEvidence["status"], string> = {
  passed: "text-green",
  failed: "text-red",
  blocked: "text-warn",
  "not checked": "text-muted",
};

export function CheckEvidencePanel({ active, running }: { active: boolean; running: boolean }) {
  const visible = useDocumentVisible();
  const [evidence, setEvidence] = useState<CheckEvidence | null>(null);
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
        if (!signal.aborted) setEvidence(result);
      } catch {
        if (!signal.aborted) setEvidence({ status: "blocked", reason: "Could not read worktree evidence." });
      } finally {
        if (!signal.aborted) timer = window.setTimeout(load, 5000);
      }
    };
    void load();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [active, visible, running, refresh]);

  return (
    <div className="shrink-0 border-b border-line/60 bg-panel px-3.5 py-1 text-[11px] text-muted">
      <div className="flex items-start gap-2">
        <details className="min-w-0 flex-1">
          <summary className="cursor-pointer">
            Current worktree check: {evidence ? <span className={statusColor[evidence.status]}>{evidence.status}</span> : "reading…"}
            {evidence?.tree && <code className="ml-2 text-faint">{evidence.tree.slice(0, 12)}</code>}
          </summary>
          <div className="space-y-1 py-1 pl-3">
            <div>Read-only snapshot of this checkout. A passing check is not a task verdict.</div>
            {evidence?.tree && <div className="break-all">Tree: <code>{evidence.tree}</code></div>}
            {!!evidence?.command?.length && <div className="break-all">Command: <code>{JSON.stringify(evidence.command)}</code></div>}
            {evidence?.reason && <div className="break-words">{evidence.reason}</div>}
          </div>
        </details>
        <button
          type="button"
          aria-label="Refresh worktree evidence"
          title="Refresh worktree evidence (does not run checks)"
          className="cursor-pointer rounded p-0.5 hover:text-bright"
          onClick={() => setRefresh((n) => n + 1)}
        >
          <RefreshCw size={12} />
        </button>
      </div>
    </div>
  );
}
