import { useEffect, useState } from "react";

type Mission = {
  Generation: number;
  Goal: string;
  Enabled: boolean;
  Decision: { State: string; Reason: string; Detail: string };
};

type Operation = "start" | "amend" | "stop" | "resume";

async function fileCriterion(path: string, content: string, draft: boolean) {
  if (draft) {
    return { ID: "draft-file", Verifier: "draft-file-receipt", Subject: path, Create: { Path: path, Draft: content } };
  }
  if (!globalThis.crypto?.subtle) {
    throw new Error("Exact-content missions require HTTPS or a localhost connection to verify the file hash.");
  }
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(content)));
  const hash = Array.from(digest, (byte) => byte.toString(16).padStart(2, "0")).join("");
  return { ID: "create-file", Verifier: "create-file-sha256", Subject: `${path}:${hash}`, Create: { Path: path, Content: content } };
}

export function MissionPanel({ session, active }: { session: string; active: boolean }) {
  const [mission, setMission] = useState<Mission | null>(null);
  const [enabled, setEnabled] = useState(false);
  const [open, setOpen] = useState(false);
  const [goal, setGoal] = useState("");
  const [path, setPath] = useState("");
  const [content, setContent] = useState("");
  const [draft, setDraft] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const url = `/api/sessions/${encodeURIComponent(session)}/mission`;

  useEffect(() => {
    if (!active || busy) return;
    const controller = new AbortController();
    let timer: number | undefined;
    const refresh = async () => {
      try {
        const response = await fetch(url, { cache: "no-store", signal: controller.signal });
        if (response.status === 404) {
          if (!controller.signal.aborted) {
            setMission(null);
            setEnabled(response.headers.get("X-Bydlak-Missions") === "enabled");
          }
          return;
        }
        if (!response.ok) return;
        const next: Mission = await response.json();
        if (!controller.signal.aborted) {
          setMission(next);
          setEnabled(next.Enabled);
        }
      } catch {
        // Keep the last known status during a disconnect.
      } finally {
        if (!controller.signal.aborted) timer = window.setTimeout(() => void refresh(), 2500);
      }
    };
    void refresh();
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [active, busy, url]);

  async function submit(operation: Operation) {
    setBusy(true);
    setError("");
    try {
      let contract;
      if (operation === "start" || operation === "amend") {
        contract = {
          Goal: goal, Deadline: new Date(Date.now() + 60 * 60 * 1000).toISOString(), MaxAttempts: 2,
          MaxCalls: draft ? 1 : 0,
          Criteria: [await fileCriterion(path, content, draft)],
        };
      }
      const response = await fetch(url, {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ Operation: operation, Generation: mission?.Generation, Contract: contract }),
      });
      if (!response.ok) throw new Error(await response.text());
      const next: Mission = await response.json();
      setMission(next);
      setEnabled(next.Enabled);
      setOpen(false);
      setGoal("");
      setPath("");
      setContent("");
      setDraft(false);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Mission request failed");
    } finally {
      setBusy(false);
    }
  }

  if (!mission && !enabled) return null;
  const state = mission?.Decision.State;
  return <section aria-label="Mission" className="shrink-0 border-b border-line px-3 py-2 text-xs text-muted">
    {mission && <div className="flex flex-wrap items-center gap-2">
      <strong className="text-bright">Mission: {mission.Goal}</strong>
      <span role="status">{state}{mission.Decision.Detail ? ` · ${mission.Decision.Detail}` : ` · ${mission.Decision.Reason.replaceAll("_", " ")}`}</span>
      {state !== "complete" && state !== "stopped" && <button type="button" className="text-red" disabled={busy} onClick={() => void submit("stop")}>Stop mission</button>}
      {enabled && state === "stopped" && <button type="button" className="text-accent" disabled={busy} onClick={() => void submit("resume")}>Resume mission</button>}
      {enabled && (state === "blocked" || state === "stopped") && <button type="button" className="text-accent" onClick={() => setOpen(!open)}>Replace contract</button>}
    </div>}
    {!mission && enabled && <button type="button" className="text-accent" onClick={() => setOpen(!open)}>New file mission</button>}
    {open && enabled && (!mission || state === "blocked" || state === "stopped") && <form className="mt-2 grid max-w-xl gap-2" onSubmit={(e) => { e.preventDefault(); void submit(mission ? "amend" : "start"); }}>
      <p>Authorize one new file. Existing files are not overwritten. Model drafts use one call to the configured provider and have no tools.</p>
      <label><input type="checkbox" checked={draft} onChange={(e) => setDraft(e.target.checked)} /> Draft with the configured model</label>
      <label>Goal <input required value={goal} onChange={(e) => setGoal(e.target.value)} className="border border-line bg-panel" /></label>
      <label>Workspace-relative file <input required value={path} onChange={(e) => setPath(e.target.value)} className="border border-line bg-panel" /></label>
      <label>{draft ? "Draft instructions" : "Exact contents"} <textarea required={draft} value={content} onChange={(e) => setContent(e.target.value)} className="block w-full border border-line bg-panel" /></label>
      <button type="submit" disabled={busy} className="justify-self-start text-accent">{mission ? "Authorize replacement" : "Authorize and start"}</button>
    </form>}
    {error && <p role="alert" className="text-red">{error}</p>}
  </section>;
}
