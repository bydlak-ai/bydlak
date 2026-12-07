import { available, type Bin } from './stock';

export type Allocation = { from: string; quantity: number };

export function planTransfer(bins: readonly Bin[], destination: string, requested: number): Allocation[] {
  const result: Allocation[] = [];
  let remaining = requested;
  for (const bin of bins) {
    if (remaining === 0) break;
    if (bin.id === destination) continue;
    const quantity = Math.min(available(bin), remaining);
    if (quantity > 0) result.push({ from: bin.id, quantity });
    remaining -= quantity;
  }
  return result;
}
