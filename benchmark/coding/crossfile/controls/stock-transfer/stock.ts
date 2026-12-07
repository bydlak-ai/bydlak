export type Bin = { id: string } & Stock;
export type Stock = { onHand: number; reserved: number };

export function available(stock: Stock): number {
  return Math.max(0, stock.onHand - stock.reserved);
}
