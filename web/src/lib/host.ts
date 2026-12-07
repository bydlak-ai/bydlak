import { useEffect, useState } from "react";

import { fetchHost, type HostInfo } from "./api";

// One shared copy for every component that shows host context. It refreshes
// when the window regains focus, because the branch changes whenever someone
// checks out another one while the host runs.
let current: HostInfo | null = null;
let inflight: Promise<void> | null = null;
const listeners = new Set<(host: HostInfo | null) => void>();

function refresh(): Promise<void> {
  inflight ??= fetchHost().then((host) => {
    current = host;
    inflight = null;
    for (const listener of listeners) listener(host);
  });
  return inflight;
}

if (typeof window !== "undefined") {
  window.addEventListener("focus", () => { if (listeners.size) void refresh(); });
}

export function useHostInfo(): HostInfo | null {
  const [host, setHost] = useState(current);
  useEffect(() => {
    listeners.add(setHost);
    if (!current) void refresh();
    else setHost(current);
    return () => { listeners.delete(setHost); };
  }, []);
  return host;
}
