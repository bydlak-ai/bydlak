import type { Layout, TabState } from "../App";
import type { LayoutNode } from "./layout";

/* ------------------------------------------------------------------ */
/* Workspace persistence — the whole window (split tree, tabs, panes)   */
/* survives a reload by mirroring the live layout into the checkout on   */
/* every change and rehydrating it on cold start. Without this a refresh */
/* drops every tab and panel back to one fresh chat.                     */
/*                                                                       */
/* Only the layout SHAPE is stored, never a chat's transcript: a chat    */
/* tab carries its bound session id, and on restore we resume that       */
/* session so its history streams back from the seam — the same path     */
/* the History view uses. Live, host-side handles (a shell's PTY, a job  */
/* terminal, a browser screencast) reconnect by their id if the host     */
/* still has them, and degrade to an empty panel if it doesn't.          */
/* ------------------------------------------------------------------ */

const endpoint = "/api/workspace";

/** Bump when the stored shape changes incompatibly: a mismatch is discarded
 *  rather than restored, so an old blob can never render a broken window
 *  against new code. There are no migrations — a clean start is the fallback. */
const SCHEMA_VERSION = 1;

/** The on-disk envelope: a version stamp wrapping the layout snapshot. */
interface Stored {
  version: number;
  layout: Layout;
}

interface Restored {
  layout: Layout;
  /** Next tab key — past every restored tab's key, so new tabs don't collide. */
  nextKey: number;
  /** Next pane/split id — past every id in the restored tree. */
  nextId: number;
}

/** Largest pane/split id anywhere in the tree (ids are shared across both). */
function maxNodeId(node: LayoutNode): number {
  if (node.kind === "pane") return node.id;
  return Math.max(node.id, maxNodeId(node.a), maxNodeId(node.b));
}

/**
 * A structurally sound split tree: every pane has a numeric id and every split
 * has a direction, a finite ratio, and two valid children. A blob that fails
 * this would later feed NaN rectangles to the renderer (rect.w * undefined),
 * so reject it here and start clean instead.
 */
function validNode(node: unknown): node is LayoutNode {
  if (!node || typeof node !== "object") return false;
  const n = node as Record<string, unknown>;
  if (n.kind === "pane") return typeof n.id === "number";
  if (n.kind === "split") {
    return (
      typeof n.id === "number" &&
      (n.dir === "right" || n.dir === "down") &&
      typeof n.ratio === "number" &&
      Number.isFinite(n.ratio) &&
      validNode(n.a) &&
      validNode(n.b)
    );
  }
  return false;
}

/**
 * A restored tab is a clean slate for anything in-flight: nothing is busy
 * after a reload (no turn is mid-stream), and a chat with a bound session
 * resumes it so its transcript reloads — a fresh, never-bound chat just
 * reopens its empty composer.
 */
function rehydrateTab(tab: TabState): TabState {
  const isChat = tab.kind === undefined || tab.kind === "chat";
  return {
    ...tab,
    ...(tab.kind === "activity" && !tab.titlePinned ? { title: "Project" } : {}),
    busy: false,
    resumeId: isChat ? (tab.sessionId ?? tab.resumeId) : tab.resumeId,
  };
}

/** Read the persisted window, or null when there's nothing usable to restore. */
function decodeWorkspace(raw: string): Restored | null {
  try {
    const parsed = JSON.parse(raw) as Stored;
    if (!parsed || typeof parsed !== "object" || parsed.version !== SCHEMA_VERSION) {
      return null;
    }
    const snap = parsed.layout;
    if (
      !snap ||
      typeof snap !== "object" ||
      !validNode(snap.root) ||
      !Array.isArray(snap.tabs) ||
      snap.tabs.length === 0 ||
      !snap.paneActive ||
      typeof snap.focusedPane !== "number"
    ) {
      return null;
    }
    const tabs = snap.tabs.filter((t) => String(t.kind) !== "messenger" &&
      !(t.kind === "surface" && String(t.surface?.kind) === "people"));
    if (!tabs.length) return null;
    const layout: Layout = {
      root: snap.root,
      tabs: tabs.map(rehydrateTab),
      paneActive: snap.paneActive,
      focusedPane: snap.focusedPane,
      focusTick: 0,
    };
    const nextKey = Math.max(0, ...layout.tabs.map((t) => t.key)) + 1;
    const nextId = maxNodeId(layout.root) + 1;
    return { layout, nextKey, nextId };
  } catch {
    return null;
  }
}

export async function loadWorkspace() {
  const res = await fetch(endpoint, { cache: "no-store" });
  const key = res.headers.get("X-Workspace-Key");
  if (!res.ok || !key) throw new Error("Could not identify this workspace");
  if (res.status === 204) return { key, restored: null };
  const restored = decodeWorkspace(await res.text());
  if (!restored) throw new Error("Unreadable workspace layout; the saved file was not changed");
  return { key, restored };
}

export type Workspace = Awaited<ReturnType<typeof loadWorkspace>>;

export async function saveWorkspace(key: string, layout: Layout) {
  const blob: Stored = { version: SCHEMA_VERSION, layout };
  const body = JSON.stringify(blob);
  const res = await fetch(endpoint, {
    method: "PUT", headers: { "Content-Type": "application/json", "X-Workspace-Key": key }, body,
    keepalive: new Blob([body]).size < 64 * 1024,
  });
  if (!res.ok) throw new Error(res.status === 409 ? "Workspace changed; reload before saving" : "Could not save workspace layout");
}
