/** Counter counts events, such as requests served. */
export class Counter {
  private value = 0;
  inc(by = 1): void {
    this.value += by;
  }
  get(): number {
    return this.value;
  }
}

/** Histogram buckets observed values, such as request latency in milliseconds. */
export class Histogram {
  private counts: number[];
  constructor(private readonly bounds: number[]) {
    this.counts = new Array(bounds.length + 1).fill(0);
  }
  observe(v: number): void {
    const i = this.bounds.findIndex((b) => v <= b);
    this.counts[i === -1 ? this.bounds.length : i]++;
  }
}

const latency = new Histogram([5, 10, 25, 50, 100, 250, 500, 1000]);

/** recordLatency times a request handler and records how long it took. */
export async function recordLatency<T>(fn: () => Promise<T>): Promise<T> {
  const start = performance.now();
  try {
    return await fn();
  } finally {
    latency.observe(performance.now() - start);
  }
}
