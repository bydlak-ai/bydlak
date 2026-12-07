import type { ReactNode } from "react";

/** A settings page title: sentence case, with one line of facts under it. */
export function SettingsTitle({ title, facts, action }: { title: string; facts: string; action?: ReactNode }) {
  return (
    <header className="settings-title">
      <div><h1>{title}</h1><p>{facts}</p></div>
      {action}
    </header>
  );
}
