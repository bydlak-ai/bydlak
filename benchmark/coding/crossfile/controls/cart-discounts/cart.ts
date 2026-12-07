import { discountFor } from './voucher';

export type Line = { kind: 'sale' | 'gift'; unitCents: number; quantity: number };

export function totalCents(lines: readonly Line[], code: string): number {
  const subtotal = lines.reduce((sum, line) => sum + line.unitCents * line.quantity, 0);
  const eligible = lines.reduce((sum, line) =>
    sum + (line.kind === 'sale' ? line.unitCents * line.quantity : 0), 0);
  return subtotal - discountFor(code, eligible);
}
