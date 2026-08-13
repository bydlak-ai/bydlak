import { Tooltip } from "./Tooltip";
import type { ModelOption } from "../lib/api";
import { contextFraction, contextLabel } from "../lib/contextLabel";

const size = 15;
const stroke = 2.5;
const radius = (size - stroke) / 2;
const circumference = 2 * Math.PI * radius;

export function ContextCircle({ id, model, projected }: { id: string; model?: ModelOption; projected?: number }) {
  const fraction = contextFraction(model?.context_length, projected);
  const color = fraction === undefined || fraction < 0.75
    ? "var(--color-accent)"
    : fraction < 0.9 ? "var(--color-warn)" : "var(--color-red)";
  const label = contextLabel(id, model, projected);
  return (
    <Tooltip side="top" label={label}>
      <span tabIndex={0} role="img" aria-label={label} className="flex shrink-0 cursor-default items-center">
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
      </span>
    </Tooltip>
  );
}
