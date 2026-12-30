import { useState } from "react";
import { MessageSquare, Search } from "lucide-react";

import type { SessionSummary } from "@/lib/api";
import { groupSessions, relativeAge } from "@/lib/shellSessions";
import { useSessionDirectory } from "@/lib/useSessionDirectory";

export function HistoryView({
  active,
  busySessions,
  onOpenSession,
}: {
  active: boolean;
  busySessions: ReadonlySet<string>;
  onOpenSession: (s: SessionSummary) => void;
}) {
  const { sessions, runs, error, retry } = useSessionDirectory(active);
  const [query, setQuery] = useState("");
  const q = query.trim().toLowerCase();
  const groups = groupSessions(sessions ?? [], runs, busySessions, "").map(({ label, rows }) => ({
    label,
    items: rows.flatMap((row) => row.kind === "session" && !row.run &&
      (row.session.title.toLowerCase().includes(q) || row.session.id.toLowerCase().includes(q)) ? [row] : []),
  })).filter(({ items }) => items.length > 0);

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col">
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto w-full max-w-2xl px-4 py-4">
          <div className="mb-3 flex items-center gap-2 rounded-md border border-line/60 px-2.5 py-1.5">
            <Search size={12} className="shrink-0 text-faint" />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search Agents…"
              className="min-w-0 flex-1 bg-transparent text-[12.5px] text-bright outline-none placeholder:text-faint"
            />
          </div>

          {error && <div className="text-faint" role="status">
            {sessions ? "Could not refresh sessions." : "Sessions unavailable."}{" "}
            <button type="button" className="underline" onClick={retry}>Retry</button>
          </div>}
          {!error && sessions === null && <div className="text-faint">Loading…</div>}
          {sessions !== null && groups.length === 0 && (
            <div className="text-[12px] text-faint">No agents found</div>
          )}
          {groups.map(({ label, items }) => (
            <div key={label} className="mb-4">
              <h3 className="mb-1.5 text-[11px] uppercase tracking-wider text-faint select-none">
                {label}
              </h3>
              <div className="space-y-0.5">
                {items.map(({ session: s, live, liveHerd }) => (
                  <button
                    key={s.id}
                    type="button"
                    onClick={() => onOpenSession(s)}
                    className="flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left text-[12.5px] text-text transition-colors hover:bg-hover"
                  >
                    <MessageSquare size={12} className="shrink-0 text-faint" />
                    <span className="min-w-0 flex-1 truncate">
                      {s.title || s.id}
                    </span>
                    <span className="shrink-0 text-[11px] text-faint">
                      {live ? "working" : liveHerd ? `${liveHerd} live sub-agent${liveHerd === 1 ? "" : "s"}` : relativeAge(s.updated_at)}
                    </span>
                  </button>
                ))}
              </div>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
