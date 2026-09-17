export function discountFor(code: string, subtotalCents: number): number {
  return code === 'SAVE10' ? Math.floor(subtotalCents / 10) : 0;
}
