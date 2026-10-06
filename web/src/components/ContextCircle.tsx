import { Tooltip } from "./Tooltip";
import type { ModelOption } from "../lib/api";
import { contextFraction, contextLabel } from "../lib/contextLabel";

const size = 15;
const stroke = 2.5;
const radius = (size - stroke) / 2;
const circumference = 2 * Math.PI * radius;

/** 11228 -> "11k", 200000 -> "200k", 950 -> "950". */
function compact(n: number): string {
  if (n < 1000) return String(n);
  if (n < 10_000) return `${(n / 1000).toFixed(1).replace(/\.0$/, "")}k`;
  if (n < 1_000_000) return `${Math.round(n / 1000)}k`;
  return `${(n / 1_000_000).toFixed(1).replace(/\.0$/, "")}M`;
}

export function ContextCircle({ id, model, projected }: { id: string; model?: ModelOption; projected?: number }) {
  const fraction = contextFraction(model?.context_length, projected);
  const color = fraction === undefined || fraction < 0.75
    ? "var(--color-accent)"
    : fraction < 0.9 ? "var(--color-warn)" : "var(--color-red)";
  const label = contextLabel(id, model, projected);
  const used = typeof projected === "number" && projected >= 0 ? projected : undefined;
  const capacity = model?.context_length && model.context_length > 0 ? model.context_length : undefined;
  // Shown beside the ring, as in the design ("4k / 200k"). An unknown window is
  // left out rather than guessed; the tooltip says it is unknown.
  const short = used === undefined ? undefined : capacity === undefined ? compact(used) : `${compact(used)} / ${compact(capacity)}`;
  return (
    <Tooltip side="top" label={label}>
      <span tabIndex={0} role="img" aria-label={label} className="flex shrink-0 cursor-default items-center gap-1.5">
        <svg aria-hidden="true" width={size} height={size} className="-rotate-90">
          <circle cx={size / 2} cy={size / 2} r={radius} fill="none"
            stroke="var(--color-line)" strokeWidth={stroke}
            strokeDasharray={fraction === undefined ? "2 2" : undefined} />
          {fraction !== undefined && fraction > 0 && (
            <circle cx={size / 2} cy={size / 2} r={radius} fill="none"
              stroke={color} strokeWidth={stroke} strokeLinecap="round"
              strokeDasharray={circumference} strokeDashoffset={circumference * (1 - fraction)}
              className="transition-[stroke-dashoffset] duration-300" />
          )}
        </svg>
        {short && <span className="font-mono text-[11px] text-muted">{short}</span>}
      </span>
    </Tooltip>
  );
}
