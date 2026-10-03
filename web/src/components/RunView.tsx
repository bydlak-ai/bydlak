import { useEffect, useRef, useState } from "react";
import { Globe, Orbit, Square, SquareTerminal } from "lucide-react";

import { TranscriptList, type TranscriptHooks } from "./ChatView";
import { CheckEvidencePanel } from "./CheckEvidencePanel";
import { fetchActivity, fetchReplay, stopRun, type ActivityRun } from "@/lib/api";
import { replayToItems, type TranscriptItem } from "@/lib/transcript";
import { useDocumentVisible } from "@/lib/useDocumentVisible";
import "./workbench.css";

const ACTIVITY_POLL_MS = 5000;
const REPLAY_POLL_MS = 2000;

export interface RunRef {
  session: string;
  label: string;
}

interface RunViewProps extends Pick<TranscriptHooks, "onOpenTerminal" | "onOpenSurface"> {
  run: RunRef;
  active: boolean;
  onBusy?: (busy: boolean) => void;
  onOpenWorkspaceTerminal?: () => void;
  onOpenWorkspaceBrowser?: () => void;
}

export function RunView(props: RunViewProps) {
  return <RunWorkbench key={props.run.session} {...props} />;
}

function RunWorkbench({
  run,
  active,
  onBusy,
  onOpenTerminal,
  onOpenSurface,
  onOpenWorkspaceTerminal,
  onOpenWorkspaceBrowser,
}: RunViewProps) {
  const [items, setItems] = useState<TranscriptItem[] | null>(null);
  const [transcriptUnavailable, setTranscriptUnavailable] = useState(false);
  const [activity, setActivity] = useState<ActivityRun | "missing" | "unavailable" | null>(null);
  const [stopState, setStopState] = useState<"pending" | "requested" | "failed" | null>(null);
  const stopPending = useRef(false);
  const scrollRef = useRef<HTMLDivElement>(null);
  const pinnedRef = useRef(true);
  const onBusyRef = useRef(onBusy);
  onBusyRef.current = onBusy;
  const docVisible = useDocumentVisible();
  const row = activity && typeof activity === "object" ? activity : null;
  const running = row?.active === true;
  const inactive = row?.active === false;

  // The shared activity feed retains its previous snapshot on failure. Stop
  // needs to distinguish an unavailable feed from a confirmed active run.
  useEffect(() => {
    if (!docVisible) return;
    let disposed = false;
    let timer: number;
    const load = async () => {
      try {
        const { runs } = await fetchActivity();
        if (!disposed) setActivity(runs.find(r => r.id === run.session) ?? "missing");
      } catch {
        if (!disposed) setActivity("unavailable");
      } finally {
        if (!disposed) timer = window.setTimeout(load, ACTIVITY_POLL_MS);
      }
    };
    void load();
    return () => { disposed = true; window.clearTimeout(timer); };
  }, [docVisible, run.session]);

  useEffect(() => {
    onBusyRef.current?.(running);
    if (inactive) setStopState(null);
  }, [inactive, running]);

  useEffect(() => {
    if (!active || !docVisible) return;
    let disposed = false;
    let timer: number;
    const load = async () => {
      let retry = !inactive;
      try {
        const events = await fetchReplay(run.session);
        if (!disposed) {
          setItems(replayToItems(events));
          setTranscriptUnavailable(false);
        }
      } catch {
        retry = true;
        if (!disposed) setTranscriptUnavailable(true);
      } finally {
        if (!disposed && retry) timer = window.setTimeout(load, REPLAY_POLL_MS);
      }
    };
    void load();
    return () => { disposed = true; window.clearTimeout(timer); };
  }, [active, docVisible, inactive, run.session]);

  useEffect(() => {
    const el = scrollRef.current;
    if (active && el && pinnedRef.current) el.scrollTop = el.scrollHeight;
  }, [active, items]);

  const onScroll = () => {
    const el = scrollRef.current;
    if (el) pinnedRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
  };

  const requestStop = async () => {
    if (!running || stopPending.current) return;
    stopPending.current = true;
    setStopState("pending");
    try {
      await stopRun(run.session);
      setStopState("requested");
    } catch {
      setStopState("failed");
    } finally {
      stopPending.current = false;
    }
  };

  const status = running ? "Running" : inactive ? "Not running" :
    activity === "missing" ? "Run not listed in recent activity" :
      activity === "unavailable" ? "Run status unavailable" : "Reading run status…";

  return (
    <section className="workbench" aria-label="Workbench">
      <header className="workbench-header">
        <p className="workbench-kicker"><Orbit size={14} aria-hidden="true" /> Workbench · Watching transcript</p>
        <h1>{run.label || "Run transcript"}</h1>
        <div className="workbench-meta">
          <span className="workbench-status" data-running={running} role="status">{status}</span>
          {row && <span>{row.kind === "scheduled" ? "Scheduled run" : "Delegated run"}{row.node ? ` · Node #${row.node}` : ""}</span>}
          {row?.stale && <span>Schedule no longer standing</span>}
          <code>{run.session}</code>
        </div>
        {(onOpenWorkspaceTerminal || onOpenWorkspaceBrowser || running) && (
          <div className="workbench-actions">
            {onOpenWorkspaceTerminal && (
              <button type="button" className="workbench-action" title="Open a workspace terminal" onClick={onOpenWorkspaceTerminal}>
                <SquareTerminal size={14} aria-hidden="true" /> Open terminal
              </button>
            )}
            {onOpenWorkspaceBrowser && (
              <button type="button" className="workbench-action" title="Open the workspace browser" onClick={onOpenWorkspaceBrowser}>
                <Globe size={14} aria-hidden="true" /> Open browser
              </button>
            )}
            {running && (
              <button type="button" className="workbench-action workbench-stop" disabled={stopState === "pending"} onClick={() => void requestStop()}>
                <Square size={13} aria-hidden="true" /> {stopState === "pending" ? "Requesting stop…" : "Stop run"}
              </button>
            )}
          </div>
        )}
        {!inactive && stopState === "failed" && <p className="workbench-error" role="alert">Could not stop run. The server did not confirm the request.</p>}
        {!inactive && stopState === "requested" && <p role="status">Stop requested. Waiting for activity to confirm the run is no longer active.</p>}
      </header>
      <CheckEvidencePanel active={active} running={running} />
      <div ref={scrollRef} onScroll={onScroll} className="workbench-transcript" role="region" aria-label="Run transcript" tabIndex={0}>
        {transcriptUnavailable && (
          <p className="workbench-transcript-message" role="status">Transcript unavailable.{!!items?.length && " Showing the last loaded transcript."}</p>
        )}
        {items?.length ? (
          <TranscriptList items={items} working={running && !transcriptUnavailable} hooks={{ onOpenTerminal, onOpenSurface }} />
        ) : !transcriptUnavailable && (
          <p className="workbench-transcript-message">{items === null ? "Loading transcript…" : running ? "Waiting for the run’s first events…" : "No transcript events."}</p>
        )}
      </div>
    </section>
  );
}
