export type Bin = { id: string } & Stock;
export type Stock = { onHand: number; reserved: number };

export function available(stock: Stock): number {
  return stock.onHand;
}
