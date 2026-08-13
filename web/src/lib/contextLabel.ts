import type { ModelOption, SessionMeta } from "./api";
import type { ContextEstimateData, Envelope } from "./types";

export interface ProjectedContext {
  model: string;
  tokens?: number;
}

function tokenCount(value?: number): number | undefined {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0 ? value : undefined;
}

function readContext(data: ContextEstimateData): ProjectedContext {
  return { model: data.model, tokens: tokenCount(data.projected_context_tokens) };
}

export function liveContext(env: Envelope, sessionId: string | null): ProjectedContext | undefined {
  if (env.depth !== 0 || env.session_id !== sessionId || env.event.kind !== "context_estimate") return undefined;
  return readContext(env.event.data);
}

export function replayContext(session?: SessionMeta): ProjectedContext | undefined {
  if (!session?.model) return undefined;
  return readContext({ model: session.model, projected_context_tokens: session.projected_context_tokens });
}

function modelWindow(capacity?: number): number | undefined {
  return tokenCount(capacity) || undefined;
}

export function contextFraction(capacity?: number, projected?: number): number | undefined {
  const window = modelWindow(capacity);
  const used = tokenCount(projected);
  if (window === undefined || used === undefined) return undefined;
  return Math.min(1, used / window);
}

export function contextLabel(id: string, model?: ModelOption, projected?: number): string {
  const window = modelWindow(model?.context_length);
  const used = tokenCount(projected);
  const tokens = (count?: number) => count === undefined ? "unknown" : `${count.toLocaleString()} tokens`;
  const source = window !== undefined && model?.context_source ? ` (${model.context_source})` : "";
  const comparable = window !== undefined && used !== undefined;
  const pressure = comparable ? ` (${Math.round(used / window * 100)}% of window)` : "";
  const headroom = comparable ? Math.max(0, window - used) : undefined;
  return `Endpoint: ${model?.endpoint || "unknown"} · Model: ${id || "unknown"} · Catalog window: ${tokens(window)}${source} · Estimated context used: ${tokens(used)}${pressure} · Estimated headroom: ${tokens(headroom)}`;
}
