import { Component, StrictMode, type ReactNode } from "react";
import { createRoot } from "react-dom/client";

import App from "./App";
import { loadWorkspace } from "./lib/workspace";
import { initHostSettings } from "./lib/hostSettings";
import { initChatMotion } from "./lib/chatMotion";
import "./motion.css";
import { initTheme } from "./lib/theme";
import { applyDisplayPreferences } from "./lib/settings";
import "./components/display-preferences.css";
import "./index.css";

initTheme();
applyDisplayPreferences();
void initHostSettings();
initChatMotion();

/**
 * Last-resort guard: a render/effect error anywhere below would otherwise blow
 * away the whole tree and leave a blank page with no way back. Catch it and
 * show the message (with a reload), so a crash is recoverable and legible
 * instead of a silent white screen.
 */
class ErrorBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state: { error: Error | null } = { error: null };
  static getDerivedStateFromError(error: Error) {
    return { error };
  }
  render() {
    if (!this.state.error) return this.props.children;
    return (
      <div className="flex h-dvh flex-col items-center justify-center gap-3 bg-canvas p-6 text-text">
        <div className="text-[13px] font-semibold text-bright">Something went wrong</div>
        <pre className="max-h-[50vh] max-w-2xl overflow-auto rounded-md border border-line bg-panel p-3 text-[11px] text-muted whitespace-pre-wrap">
          {String(this.state.error?.stack || this.state.error)}
        </pre>
        <button
          type="button"
          onClick={() => window.location.reload()}
          className="rounded-md bg-btn px-3 py-1.5 text-[12.5px] font-semibold text-canvas hover:bg-bright"
        >
          Reload
        </button>
      </div>
    );
  }
}

const root = createRoot(document.getElementById("root")!);
root.render(<p role="status">Restoring workspace…</p>);
loadWorkspace().then(workspace => {
  root.render(<StrictMode><ErrorBoundary><App workspace={workspace} /></ErrorBoundary></StrictMode>);
}).catch((error: unknown) => {
  root.render(<div role="alert">{String(error)}. <button onClick={() => location.reload()}>Retry</button></div>);
});
