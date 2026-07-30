import { Tooltip } from "./Tooltip";
import type { ModelOption } from "../lib/api";
import { contextLabel } from "../lib/contextLabel";

export function ContextCircle({ id, model, used }: { id: string; model?: ModelOption; used?: number }) {
  const label = contextLabel(id, model, used);
  return (
    <Tooltip side="top" label={label}>
      <span tabIndex={0} aria-label={label} className="shrink-0 cursor-default text-xs text-muted">
        Context: {model?.context_length?.toLocaleString() ?? "unknown"}
      </span>
    </Tooltip>
  );
}
