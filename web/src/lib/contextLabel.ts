import type { ModelOption } from "./api";

export function contextLabel(id: string, model?: ModelOption, lastUsage?: number): string {
  const capacity = model?.context_length ? `${model.context_length.toLocaleString()} tokens (${model.context_source})` : "unknown";
  const usage = lastUsage === undefined ? "unknown" : `${lastUsage.toLocaleString()} tokens`;
  return `Endpoint: ${model?.endpoint || "unknown"} · Model: ${id} · Context limit: ${capacity} · Latest response usage: ${usage}`;
}
