import { useEffect, useState } from "react";
import { fetchActivity, fetchSessions, type ActivityRun, type SessionSummary } from "./api";
import { useDocumentVisible } from "./useDocumentVisible";

export function useSessionDirectory(active: boolean) {
  const [sessions, setSessions] = useState<SessionSummary[] | null>(null);
  const [runs, setRuns] = useState<ActivityRun[]>([]);
  const [error, setError] = useState(false);
  const [generation, retry] = useState(0);
  const visible = useDocumentVisible();
  useEffect(() => {
    if (!active || !visible) return;
    let alive = true;
    function poll(load: () => Promise<void>) {
      let timer: number;
      function tick() {
        void load().finally(() => { if (alive) timer = window.setTimeout(tick, 5000); });
      }
      tick();
      return () => window.clearTimeout(timer);
    }
    const stopSessions = poll(() => fetchSessions().then((items) => {
      if (alive) { setSessions(items); setError(false); }
    }, () => { if (alive) setError(true); }));
    const stopActivity = poll(() => fetchActivity().then((activity) => {
      if (alive) setRuns(activity.runs ?? []);
    }, () => { if (alive) setRuns([]); }));
    return () => { alive = false; stopSessions(); stopActivity(); };
  }, [active, visible, generation]);
  return { sessions, runs, error, retry: () => retry((n) => n + 1) };
}
